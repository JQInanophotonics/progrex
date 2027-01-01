package main

import (
	"bufio"
	"fmt"
	"math"
)

// pixelMouse turns on mouse reports in pixels (mode 1016), which tell one
// letter from the next, where the terminal has them. Terminals differ on what
// a pixel is, so it compares: it turns them on at a press, whose cell it knows,
// and keeps them only if what comes next is that place in the pane's pixels.
type pixelMouse struct {
	state    int // 0 not tried, 1 comparing, 2 on, 3 not usable
	col, row int // the cell of the press
	downRow  int
	sure     bool // the terminal has said it's on
}

const pixelOn, pixelOff = "\x1b[?1016h\x1b[?1016$p", "\x1b[?1016l" // on, and say so

// place works out where in the pane an event was, in cells and in pixels.
func (p *pixelMouse) place(ev termEvent, ws winSize, w *bufio.Writer) termEvent {
	cw, ch := float64(ws.xpix/ws.cols), float64(ws.ypix/ws.rows)
	rx, ry := float64(ev.col), float64(ev.row)
	px := p.state == 2
	if p.state == 1 && ev.mouse == mouseDown {
		// The last press was let go before they came. It's pixels if the terminal
		// said so, or past the last cell.
		if p.col, p.row = ev.col, ev.row; p.sure || (ev.col > ws.cols || ev.row > ws.rows) && ev.col <= ws.xpix && ev.row <= ws.ypix {
			p.state, px = 2, true
		}
	} else if p.state == 1 {
		cellFar := math.Max(math.Abs(rx-float64(p.col)), 2*math.Abs(ry-float64(p.row)))
		pixFar := math.Max(math.Abs(rx/cw+0.5-float64(p.col)), 2*math.Abs(ry/ch+0.5-float64(p.row)))
		switch {
		case pixFar <= 6 && cellFar > 8:
			p.state, px = 2, true
			ev.first = true
		case cellFar > 8:
			p.state = 3
			fmt.Fprint(w, pixelOff)
			w.Flush()
			ev.col, ev.row = p.col, p.row // can't tell where it was
			rx, ry = float64(p.col), float64(p.row)
		}
	}
	if px {
		ev.x, ev.y = rx, ry
		ev.col, ev.row = int(rx/cw)+1, int(ry/ch)+1
	} else {
		ev.x, ev.y = (rx-0.5)*cw, (ry-0.5)*ch
	}
	if ev.mouse == mouseDown {
		p.downRow = ev.row
		if p.state == 0 {
			p.state, p.col, p.row = 1, ev.col, ev.row
			fmt.Fprint(w, pixelOn)
			w.Flush()
		}
	} else if ev.mouse != mouseDrag { // it was let go
		if ev.click = ev.row == p.downRow; ev.click {
			ev.mouse = mouseNone
		} else {
			ev.mouse = mouseUp
		}
	}
	return ev
}
