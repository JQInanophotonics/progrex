package main

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
	"io"
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

// screen is a terminal that only knows the image commands the viewer uses.
type screen struct {
	imgs   map[int]*image.RGBA
	places map[int][4]int // row, source y, height, rows
	part   string
	head   map[string]string
}

var kittyRE = regexp.MustCompile("(?s)\x1b\\[(\\d+);1H|\x1b\\[H|\x1b_G(.*?)\x1b\\\\")

func (s *screen) feed(t *testing.T, out string) {
	row := 1
	for _, m := range kittyRE.FindAllStringSubmatch(out, -1) {
		if m[2] == "" {
			row = 1
			fmt.Sscan(m[1], &row)
			continue
		}
		head, data, _ := strings.Cut(m[2], ";")
		k := map[string]string{}
		for _, kv := range strings.Split(head, ",") {
			a, b, _ := strings.Cut(kv, "=")
			k[a] = b
		}
		n := func(h map[string]string, key string) (v int) { fmt.Sscan(h[key], &v); return v }
		switch k["a"] {
		case "t", "":
			if k["a"] == "t" {
				s.head, s.part = k, ""
			}
			if s.part += data; k["m"] == "0" {
				raw, _ := base64.StdEncoding.DecodeString(s.part)
				z, err := zlib.NewReader(bytes.NewReader(raw))
				if err != nil {
					t.Fatal(err)
				}
				img := image.NewRGBA(image.Rect(0, 0, n(s.head, "s"), n(s.head, "v")))
				io.ReadFull(z, img.Pix)
				s.imgs[n(s.head, "i")] = img
			}
		case "p":
			if s.imgs[n(k, "i")] == nil {
				t.Fatal("places an image that isn't there")
			}
			s.places[n(k, "i")] = [4]int{row, n(k, "y"), n(k, "h"), n(k, "r")}
		case "d":
			delete(s.places, n(k, "i"))
			if k["d"] == "I" {
				delete(s.imgs, n(k, "i"))
			}
		}
	}
}

func TestTilesShowTheList(t *testing.T) {
	const width, cellH, rows = 6, 7, 11
	rng := rand.New(rand.NewSource(1))
	list := image.NewRGBA(image.Rect(0, 0, width, 1200))
	for i := range list.Pix {
		list.Pix[i] = byte(rng.Intn(256)) | 1
		if i%4 == 3 {
			list.Pix[i] = 255
		}
	}
	for y := 300; y < 420; y++ { // an empty part
		clear(list.Pix[y*list.Stride : (y+1)*list.Stride])
	}
	var s tileSet
	term := screen{imgs: map[int]*image.RGBA{}, places: map[int][4]int{}}
	next, gen, offset := 1, 0, 0
	for step := range 600 {
		all := false
		switch rng.Intn(5) {
		case 0:
			y := rng.Intn(1200)
			copy(list.Pix[y*list.Stride:], []byte{9, byte(step), 7, 255})
			gen++
		case 1:
			offset = rng.Intn(1200 - rows*cellH)
		case 2:
			all = rng.Intn(5) == 0
		default:
			offset = max(0, min(1200-rows*cellH, offset+rng.Intn(21)-10))
		}
		var buf bytes.Buffer
		w := bufio.NewWriter(&buf)
		v := tileView{look: fmt.Sprint(gen), offset: offset, width: width, cellH: cellH, cols: 1, rows: rows, blank: true, all: all, nextID: &next,
			render: func(top, height int) *image.RGBA {
				img := image.NewRGBA(image.Rect(0, 0, width, height))
				if top < 1200 {
					copy(img.Pix, list.Pix[top*list.Stride:])
				}
				return img
			},
			fadeEdge: func(*image.RGBA, bool, float64) {}}
		if rng.Intn(2) == 0 {
			v.fade, v.top, v.bottom = 2, float64(rng.Intn(2)), float64(rng.Intn(2))
		}
		s.show(w, v)
		w.Flush()
		term.feed(t, buf.String())
		got := image.NewRGBA(image.Rect(0, 0, width, rows*cellH))
		used := map[int]bool{}
		for id, p := range term.places {
			if p[2] != p[3]*cellH {
				t.Fatalf("step %d: %d pixels in %d rows", step, p[2], p[3])
			}
			for r := range p[3] {
				if used[p[0]+r] {
					t.Fatalf("step %d: two images in row %d", step, p[0]+r)
				}
				used[p[0]+r] = true
			}
			copy(got.Pix[(p[0]-1)*cellH*got.Stride:], term.imgs[id].Pix[p[1]*got.Stride:(p[1]+p[2])*got.Stride])
		}
		if want := list.Pix[offset*list.Stride:][:len(got.Pix)]; !bytes.Equal(got.Pix, want) {
			t.Fatalf("step %d: at %d the screen doesn't show the list", step, offset)
		}
		if len(term.imgs) > 2*keepTiles+10 {
			t.Fatalf("step %d: %d images are kept", step, len(term.imgs))
		}
	}
}

// A part of the list is the same pixels as in the whole of it, also when it
// goes past the end.
func TestPartOfTheList(t *testing.T) {
	fonts, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	l, _ := parseMarkdown(sample)
	draw := func(part bool, top, height int) []byte {
		r := &renderer{fonts: fonts, scale: 1, pal: lightPalette, part: part}
		return r.Render(l, 300, height, float64(top)).Pix
	}
	const width, height = 300, 900
	whole := draw(false, 0, height)
	_, contentH := layout(l)
	for top := 0; top < int(contentH); top += 24 {
		for i, v := range draw(true, top, height-top) {
			if d := int(v) - int(whole[top*width*4+i]); d < -2 || d > 2 { // rounding
				t.Fatalf("the part from %d isn't what's there", top)
			}
		}
	}
}
