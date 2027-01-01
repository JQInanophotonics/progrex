package main

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
)

// encoded is an image as the kitty protocol's raw format takes it: 32-bit
// RGBA with straight alpha, zlib-compressed (f=32, o=z). It's quicker to
// make than a PNG, which tries five filters on every row, and comes out
// smaller for these images, which are mostly transparent.
type encoded struct {
	data []byte
	w, h int
}

func encodeImage(img *image.RGBA) encoded {
	b := img.Bounds()
	var buf bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&buf, zlib.BestSpeed)
	row := make([]byte, b.Dx()*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		src := img.Pix[img.PixOffset(b.Min.X, y):][:len(row)]
		for i := 0; i < len(row); i += 4 {
			switch a := src[i+3]; a {
			case 0, 255:
				copy(row[i:i+4], src[i:i+4])
			default: // image.RGBA is premultiplied; the protocol wants straight
				for c := 0; c < 3; c++ {
					row[i+c] = uint8(min(255, (int(src[i+c])*255+int(a)/2)/int(a)))
				}
				row[i+3] = a
			}
		}
		zw.Write(row)
	}
	zw.Close()
	return encoded{buf.Bytes(), b.Dx(), b.Dy()}
}

// kittyUploadEncoded transmits e as image id without placing it.
func kittyUploadEncoded(w *bufio.Writer, e encoded, id int) {
	data := base64.StdEncoding.EncodeToString(e.data)
	const chunk = 4096
	for i := 0; i < len(data); i += chunk {
		end := min(i+chunk, len(data))
		more := 0
		if end < len(data) {
			more = 1
		}
		if i == 0 {
			fmt.Fprintf(w, "\x1b_Ga=t,f=32,o=z,s=%d,v=%d,i=%d,q=2,m=%d;%s\x1b\\", e.w, e.h, id, more, data[i:end])
		} else {
			fmt.Fprintf(w, "\x1b_Gm=%d;%s\x1b\\", more, data[i:end])
		}
	}
}
