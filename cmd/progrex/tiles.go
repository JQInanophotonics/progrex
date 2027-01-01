package main

import (
	"bufio"
	"bytes"
	"fmt"
	"image"
	"slices"
	"sync"
)

// The list is on screen as tiles: bands of it a few cells tall, each an image
// of its own. Only the ones in view are drawn and sent, and one whose pixels
// are the same as before isn't sent again, so a key press costs a tile or two
// however long the list is, also over a slow network. Scrolling only places the
// tiles elsewhere.
//
// An image can only start at a cell, and the list scrolls by pixels. So a tile
// has one more cell of the list under it than its own part, and each cell on
// screen shows the tile its first pixel is in.

// tileRows is how many cell rows a tile is, without the extra one.
const tileRows = 4

// keepTiles is how many tiles to keep on each side of the view, for scrolling
// back.
const keepTiles = 20

type tile struct {
	id   int    // its image, 0 when there's nothing in it
	px   []byte // its pixels
	look string // what the list looked like when it was last drawn
	at   string // where it's placed, "" when it isn't
}

type tileSet struct {
	grid    string // the sizes they were cut for
	tiles   map[int]*tile
	bands   [2]int // the faded top and bottom edges, 0 for none
	bandKey string
	sent    int // how many bytes the last show sent
}

// tileView is what to show.
type tileView struct {
	look        string // changes when anything in the list does
	offset      int    // the pixel of the list that's at the top
	width       int
	cellH       int
	cols, rows  int
	blank       bool    // an empty pixel is clear, so an empty tile needs no image
	fade        int     // how many rows the faded edges take
	top, bottom float64 // how strong they are
	render      func(top, height int) *image.RGBA
	fadeEdge    func(img *image.RGBA, top bool, strength float64)
	all         bool // the terminal has lost the images
	nextID      *int
}

func (s *tileSet) show(w *bufio.Writer, v tileView) {
	var drop []int // images that aren't needed once the new ones are there
	if grid := fmt.Sprint(v.width, v.cellH, v.cols); v.all || grid != s.grid {
		for _, t := range s.tiles {
			drop = append(drop, t.id)
		}
		drop = append(drop, s.bands[:]...)
		*s = tileSet{grid: grid, tiles: map[int]*tile{}}
	}
	s.sent = 0
	h := tileRows * v.cellH
	first, last := v.offset/h, (v.offset+(v.rows-1)*v.cellH)/h

	// Draw the ones that may have changed, and send those that did.
	from, to := -1, 0
	for i := first; i <= last; i++ {
		if t := s.tiles[i]; t == nil || t.look != v.look {
			if from < 0 {
				from = i
			}
			to = i
		}
	}
	if from >= 0 {
		img := v.render(from*h, (to-from+1)*h+v.cellH)
		type job struct {
			t   *tile
			y   int
			enc encoded
		}
		var jobs []*job
		for i := from; i <= to; i++ {
			y := (i - from) * h
			px := img.Pix[y*img.Stride : (y+h+v.cellH)*img.Stride]
			t := s.tiles[i]
			if t == nil {
				t = &tile{}
				s.tiles[i] = t
			} else if bytes.Equal(px, t.px) {
				t.look = v.look
				continue
			}
			t.px, t.look = slices.Clone(px), v.look
			if t.id != 0 {
				drop = append(drop, t.id)
			}
			t.id, t.at = 0, ""
			if !v.blank || !empty(px) {
				jobs = append(jobs, &job{t: t, y: y})
			}
		}
		var wg sync.WaitGroup
		for _, j := range jobs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				j.enc = encodeImage(img.SubImage(image.Rect(0, j.y, v.width, j.y+h+v.cellH)).(*image.RGBA))
			}()
		}
		wg.Wait()
		for _, j := range jobs {
			j.t.id = s.send(w, j.enc, v.nextID)
		}
	}

	// The faded edges are images of their own, cut from the tiles.
	a, b := 0, v.rows
	if v.top > 0 {
		a = v.fade
	}
	if v.bottom > 0 {
		b -= v.fade
	}
	key := fmt.Sprint(v.offset, v.fade, v.rows, v.top, v.bottom)
	for i := first; i <= last; i++ {
		key += fmt.Sprint(" ", s.tiles[i].id)
	}
	bands := s.bands
	if key != s.bandKey {
		s.bandKey = key
		drop = append(drop, bands[:]...)
		bands = [2]int{}
		for k, strength := range []float64{v.top, v.bottom} {
			if strength <= 0 || v.fade == 0 {
				continue
			}
			y0 := v.offset
			if k == 1 {
				y0 += (v.rows - v.fade) * v.cellH
			}
			img := image.NewRGBA(image.Rect(0, 0, v.width, v.fade*v.cellH))
			for y := 0; y < v.fade*v.cellH; y += v.cellH {
				i := (y0 + y) / h
				copy(img.Pix[y*img.Stride:(y+v.cellH)*img.Stride], s.tiles[i].px[(y0+y-i*h)*img.Stride:])
			}
			v.fadeEdge(img, k == 0, strength)
			bands[k] = s.send(w, encodeImage(img), v.nextID)
		}
	}

	// Put it all in place at once.
	open := false
	out := func(f func()) {
		if !open {
			open = true
			fmt.Fprint(w, "\x1b[?2026h")
		}
		f()
	}
	if bands != s.bands {
		s.bands = bands
		for k, id := range bands {
			if id != 0 {
				out(func() { kittyPlaceAt(w, 1+k*(v.rows-v.fade), id, 0, v.width, v.fade*v.cellH, v.cols, v.fade) })
			}
		}
	}
	for i, t := range s.tiles {
		// The rows of the screen whose first pixel is in the tile.
		r0 := max(a, (i*h-v.offset+v.cellH-1)/v.cellH)
		if i*h <= v.offset {
			r0 = a
		}
		r1 := b
		if end := (i+1)*h - v.offset; end <= 0 {
			r1 = 0
		} else {
			r1 = min(b, (end+v.cellH-1)/v.cellH)
		}
		if i < first || i > last || r0 >= r1 || t.id == 0 {
			if t.at != "" {
				t.at = ""
				out(func() { kittyUnplace(w, t.id) })
			}
			if i < first-keepTiles || i > last+keepTiles {
				if t.id != 0 {
					drop = append(drop, t.id)
				}
				delete(s.tiles, i)
			}
			continue
		}
		y := v.offset + r0*v.cellH - i*h
		if at := fmt.Sprint(r0, r1, y); at != t.at {
			t.at = at
			out(func() { kittyPlaceAt(w, 1+r0, t.id, y, v.width, (r1-r0)*v.cellH, v.cols, r1-r0) })
		}
	}
	for _, id := range drop {
		if id != 0 {
			out(func() { kittyDelete(w, id) })
		}
	}
	if open {
		fmt.Fprint(w, "\x1b[?2026l")
	}
}

func (s *tileSet) send(w *bufio.Writer, e encoded, next *int) int {
	id := *next
	*next++
	s.sent += len(e.data) * 4 / 3
	kittyUploadEncoded(w, e, id)
	return id
}

func empty(px []byte) bool {
	for _, b := range px {
		if b != 0 {
			return false
		}
	}
	return true
}
