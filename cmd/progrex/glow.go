package main

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"time"
)

// What's running now is solid in the accent with a soft glow around it: a step
// of the plan's flowchart, or an item of the todo list. Three dots move in it
// for as long as it runs. The viewer shows those as small images it swaps, so
// the list doesn't have to be drawn again.
const (
	glowEdge  = 0.6  // how strong the glow is at the shape's edge
	stepReach = 11.0 // how far it goes from a step, in points
	itemReach = 5.0  // and from an item's box

	dotSize   = 5.0
	dotSpace  = 3.0
	dotsW     = 3*dotSize + 2*dotSpace
	dotsGap   = 9.0 // from the text
	dotJump   = 3.0 // how high they jump
	dotRest   = 0.45
	dotFrames = 14 // images in a cycle
	dotCycle  = 1200 * time.Millisecond
)

// glowShape is what a glow surrounds, in points.
type glowShape struct {
	cx, cy, w, h, rad, reach float64
	diamond                  bool
}

// away is how far a point is from the shape: below 0 inside it.
func (g glowShape) away(x, y float64) float64 {
	x, y = math.Abs(x-g.cx), math.Abs(y-g.cy)
	w, h := g.w/2, g.h/2
	if g.diamond {
		// The nearest point of the side from (w, 0) to (0, h).
		t := math.Max(0, math.Min(1, ((w-x)*w+y*h)/(w*w+h*h)))
		return math.Copysign(math.Hypot(x-w*(1-t), y-h*t), x/w+y/h-1)
	}
	rad := math.Min(g.rad, math.Min(w, h))
	qx, qy := x-w+rad, y-h+rad
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - rad
}

// glow draws g's glow, a strong at its edge and nothing inside it.
func (r *renderer) glow(img *image.RGBA, g glowShape, a float64) {
	s := r.scale
	box := image.Rect(int((g.cx-g.w/2-g.reach)*s), int((g.cy-g.h/2-g.reach)*s),
		int(math.Ceil((g.cx+g.w/2+g.reach)*s)), int(math.Ceil((g.cy+g.h/2+g.reach)*s))).Intersect(img.Bounds())
	if box.Empty() {
		return
	}
	mask := image.NewAlpha(box)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			d := g.away((float64(x)+0.5)/s, (float64(y)+0.5)/s)
			if d >= g.reach || d*s < -0.5 {
				continue
			}
			if r.clear { // solid under it, for the same reason tints are
				if i := img.PixOffset(x, y); img.Pix[i+3] == 0 {
					img.SetRGBA(x, y, r.pal.bg)
				}
			}
			t := 1 - math.Max(0, d)/g.reach
			mask.Pix[mask.PixOffset(x, y)] = uint8(math.Round(255 * a * t * t * math.Min(1, d*s+0.5)))
		}
	}
	draw.DrawMask(img, box, image.NewUniform(r.pal.accent), image.Point{}, mask, box.Min, draw.Over)
}

// workDots draws the dots with the first one's left edge at x and their
// centers on cy, at a frame of their cycle: each jumps and lights up in turn.
func (r *renderer) workDots(img *image.RGBA, x, cy float64, frame int, col color.RGBA) {
	under := r.pal.bg
	if col == r.pal.check { // they're in the running step
		under = r.pal.accent
	}
	for i := 0; i < 3; i++ {
		t := math.Mod(float64(frame)/dotFrames-float64(i)*0.16+1, 1)
		up := 0.0
		if t < 0.5 {
			up = math.Pow(math.Sin(2*math.Pi*t), 2)
			if t > 0.25 {
				up = math.Pow(math.Cos(2*math.Pi*(t-0.25)), 2)
			}
		}
		r.fillCircle(img, x+dotSize/2+float64(i)*(dotSize+dotSpace), cy-dotJump*up+dotJump/3, dotSize/2, mix(under, col, dotRest+(1-dotRest)*up))
	}
}

// dotSpot is where a row's dots go: their left edge, center line and scale.
type dotSpot struct {
	x, y, k float64
	step    bool // on the accent, not after an item's text
}

// rowDots is where the dots go in a row of the list, if something in it runs.
func (r *renderer) rowDots(rw row) (dotSpot, bool) {
	switch {
	case rw.kind != rowItem:
	case rw.item.kind == kindPlan:
		if x, y, k, ok := stepAt(rw); ok {
			dx, dy := r.stepDots(activeStep(rw.item.blocks))
			return dotSpot{x + dx*k, y + dy*k, k, true}, true
		}
	case rw.item.kind == kindTask && rw.item.Status == StatusActive:
		return dotSpot{r.itemDots(rw.item), rw.center + rw.item.textExtra(), 1, false}, true
	}
	return dotSpot{}, false
}

// stepDots is where a running step's dots start, from its center: after its
// text, or under it in a diamond.
func (r *renderer) stepDots(n *flowNode) (dx, dy float64) {
	last := float64(len(n.lines)-1) / 2 * flowLine
	if n.shape == shapeDiamond {
		return -dotsW / 2, last + 11
	}
	w := 0.0
	for _, l := range n.lines {
		w = math.Max(w, r.widthAt(l, flowSize, weightBold))
	}
	return w/2 - (dotsW+dotsGap)/2 + dotsGap, 0
}

// itemDots is where an active item's dots start: after its last line, which
// wrapping leaves room for.
func (r *renderer) itemDots(it *Item) float64 {
	lines, _ := itemLines(it)
	return marginLeft + indent + it.in + nestedBy(it.Depth, it.room) + textX + r.textWidth(lines[len(lines)-1], true, 0) + dotsGap
}

// stepGlow is the glow of a running step with its center at (cx, cy).
func (n *flowNode) stepGlow(cx, cy float64) glowShape {
	g := glowShape{cx: cx, cy: cy, w: n.w, h: n.h, rad: 7, reach: stepReach, diamond: n.shape == shapeDiamond}
	if n.shape == shapeRound {
		g.rad = n.h / 2
	}
	return g
}

// itemGlow is the glow of an active item's box, in a row starting at left.
func itemGlow(left, cy float64) glowShape {
	return glowShape{cx: left + boxCenter, cy: cy, w: boxSize, h: boxSize, rad: boxRadius, reach: itemReach}
}
