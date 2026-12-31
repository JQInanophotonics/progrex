package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Layout constants in points, measured from the reference design (a 2x
// screenshot of a Things-style project list). Every vertical position is
// relative to the center line of the row it belongs to.
const (
	fontSize  = 13.5
	titleSize = 14.5
	indent    = 18.0 // content starts this far in, under its title
	// Apple's SF Pro tracking at 14pt is -0.154pt; the static fonts don't
	// apply it on their own.
	tracking = -0.011 // em

	// No padding of its own: the margins are just enough that the active
	// row's highlight (activeInset past the content) meets the pane's edges.
	marginLeft  = 14.0
	marginRight = 16.0
	marginTop   = 22.0 // center line of the first row
	marginBot   = 6.0

	iconCenterX    = 8.0 // from the content's left edge
	textX          = 21.0
	baselineOffset = 5.0 // baseline below a row's center line

	dividerOffset = -20.0 // the divider above a header
	firstItemGap  = 32.0  // header center to first item center
	itemPitch     = 26.0
	lineH         = 18.0 // between a wrapped item's lines
	groupGap      = 47.0 // last item center to next header center
	emptyGroupGap = 40.0 // header center to next header center when a group has no items
	partGap       = 36.0 // the same two gaps before a part of the Todo section
	emptyPartGap  = 28.0

	boxSize   = 12.0
	boxRadius = 3.0
	boxStroke = 1.0
	boxCenter = 7.0 // checkbox center from the content's left edge

	activeInset = 6.0 // active row highlight extends this far left of the content edge
)

type palette struct {
	bg, title, text, doneText, divider, box, accent, activeBg, check color.RGBA
	red, green                                                       color.RGBA // the theme's, if it said
}

var lightPalette = palette{
	bg:       rgb(255, 255, 255),
	title:    rgb(37, 39, 43),
	text:     rgb(18, 20, 23),
	doneText: rgb(150, 153, 158),
	divider:  rgb(230, 232, 236),
	box:      rgb(193, 195, 198),
	accent:   rgb(49, 95, 189),
	activeBg: rgb(232, 238, 249),
	check:    rgb(255, 255, 255),
}

var darkPalette = palette{
	bg:       rgb(30, 31, 34),
	title:    rgb(236, 237, 239),
	text:     rgb(226, 228, 231),
	doneText: rgb(128, 131, 137),
	divider:  rgb(58, 60, 64),
	box:      rgb(96, 99, 105),
	accent:   rgb(84, 136, 238),
	activeBg: rgb(37, 49, 72),
	check:    rgb(255, 255, 255),
}

func rgb(r, g, b uint8) color.RGBA { return color.RGBA{r, g, b, 255} }

// themedPalette derives the design's colors from a terminal theme: text in
// the foreground color, grays mixed from foreground toward background in the
// same proportions as the reference, and the theme's blue as the accent.
func themedPalette(fg, bg, accent color.RGBA) palette {
	doneT, dividerT, boxT := grayMix(bg)
	check := bg // on the accent: whichever is easier to read
	if contrast(fg, accent) > contrast(bg, accent) {
		check = fg
	}
	return palette{
		bg:       bg,
		title:    fg,
		text:     fg,
		doneText: mix(fg, bg, doneT),
		divider:  mix(fg, bg, dividerT),
		box:      mix(fg, bg, boxT),
		accent:   accent,
		activeBg: mix(accent, bg, 0.84),
		check:    check,
	}
}

// grayMix is how far from the foreground toward the background each gray
// sits: done text, dividers, checkboxes.
func grayMix(bg color.RGBA) (doneT, dividerT, boxT float64) {
	if luminance(bg) < 0.18 {
		// Dim grays read darker on a dark background; keep them visible.
		return 0.48, 0.84, 0.62
	}
	// Measured on the light reference.
	return 0.56, 0.895, 0.74
}

// ink is the accent for text and thin lines: toward the text's color as far
// as it takes to read it on the background.
func (p palette) ink() color.RGBA {
	c := p.accent
	for t := 0.1; t < 1 && contrast(c, p.bg) < 3.5; t += 0.1 {
		c = mix(p.accent, p.text, t)
	}
	return c
}

// contrast is how well two colors stand apart, from 1 to 21, as WCAG has it.
func contrast(a, b color.RGBA) float64 {
	x, y := luminance(a), luminance(b)
	return (math.Max(x, y) + 0.05) / (math.Min(x, y) + 0.05)
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	l := func(x, y uint8) uint8 { return uint8(math.Round(float64(x) + (float64(y)-float64(x))*t)) }
	return color.RGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), 255}
}

// luminance is relative luminance in 0..1 (sRGB, linearized).
func luminance(c color.RGBA) float64 {
	lin := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

type renderer struct {
	size       float64 // the text size, when it is not fontSize
	fonts      *fontSet
	scale      float64
	pal        palette
	words      []string       // what's being looked for, to highlight in the plan
	marks      map[int][]span // find matches to highlight, by row index
	empty      string         // a message over the list, such as when nothing matches
	emptyAlpha float64        // how far it has faded in
	// geo, when it has a row for each of layout's rows, says where each row
	// is and how open it is, for collapsing; geoH is the content height then.
	geo  []rowGeo
	geoH float64
	// ring is the current match's outline, drawn over the rows where it is
	// on its way to; nil draws none.
	ring *ringGeo
	sel  string // the selected stop's key
	peek bool   // if it's a step, its todo is open
	dots bool   // draw the working dots too, standing still
	// clear leaves the background transparent, so the pane's own shows
	// through. What's drawn on it is solid all the same.
	clear bool
}

// px is the text size in device pixels.
func (r *renderer) px() float64 {
	if r.size > 0 {
		return r.size * r.scale
	}
	return fontSize * r.scale
}

// premul is c (opaque) at opacity a, premultiplied as image.RGBA wants.
func premul(c color.RGBA, a float64) color.RGBA {
	a = math.Max(0, math.Min(1, a))
	f := func(v uint8) uint8 { return uint8(math.Round(float64(v) * a)) }
	return color.RGBA{f(c.R), f(c.G), f(c.B), uint8(math.Round(255 * a))}
}

// tint is the accent laid over the background at opacity a. It's a solid
// color even when the background is the pane's: Rex on iPhone draws
// see-through colors too dark, which turns a light tint gray.
func (r *renderer) tint(a float64) color.RGBA { return r.solid(r.pal.accent, a) }

// solid is tint in another color.
func (r *renderer) solid(c color.RGBA, a float64) color.RGBA { return mix(c, r.pal.bg, 1-a) }

func reversed(pts [][2]float64) [][2]float64 {
	out := make([][2]float64, len(pts))
	for i, p := range pts {
		out[len(pts)-1-i] = p
	}
	return out
}

// fillRing fills outer with inner cut out of it: the inner contour runs the
// other way round, which makes a hole, so nothing paints the background.
func (r *renderer) fillRing(img *image.RGBA, outer, inner [][2]float64, col color.RGBA) {
	p := r.path(img)
	p.poly(outer)
	p.poly(reversed(inner))
	p.fill(col)
}

// layout positions every row so the viewer can scroll to the active item.
type rowKind int

const (
	rowHeader rowKind = iota
	rowItem
)

type row struct {
	kind   rowKind
	center float64 // the first line's center, in points from the top of the content
	extra  float64 // how much taller than one line it is: its wrapped lines
	group  *Group
	item   *Item
}

func layout(l *List) (rows []row, height float64) { return layoutVis(l, nil) }

// layoutVis lays out every row, but only the rows in vis take up room (all
// of them when vis is nil).
func layoutVis(l *List, vis []bool) (rows []row, height float64) {
	if vis == nil {
		return layoutOpen(l, nil)
	}
	open := make([]float64, len(vis))
	for i, v := range vis {
		if v {
			open[i] = 1
		}
	}
	return layoutOpen(l, open)
}

// layoutOpen is the layout with each row taking up its share of room: open
// is 1 for a row that shows, 0 for one folded away, and in between while it
// folds (all 1 when open is nil). Rows stack like an accordion, so folding
// rows shrink into their own slots and never overlap their neighbors. With
// only 0s and 1s it's exactly the layout of the rows that show.
func layoutOpen(l *List, open []float64) (rows []row, height float64) {
	w := func(i int) float64 {
		if open == nil {
			return 1
		}
		if i < len(open) {
			return math.Max(0, math.Min(1, open[i]))
		}
		return 0
	}
	y := marginTop // center of the next group's header
	bottom := 0.0  // the lowest edge of anything showing
	for gi := range l.Groups {
		g := &l.Groups[gi]
		head := 1.0
		if g.Title != "" {
			head = w(len(rows))
			// A folding header rises a little into the gap above it.
			rows = append(rows, row{kind: rowHeader, center: y - (1-head)*itemPitch/2, group: g})
			if head > 0 {
				low := itemPitch / 2
				if g.folded {
					low = 16
				}
				bottom = math.Max(bottom, rows[len(rows)-1].center+low*head+marginBot)
			}
		}
		// Items stack from the top of the first item's slot.
		cursor := y + firstItemGap - itemPitch/2
		if g.Title == "" {
			cursor = y - itemPitch/2 // an untitled group's items start where its header would be
		}
		sum, room := 0.0, 0.0 // how many items show, and the room they take
		for ii := range g.Items {
			wi := w(len(rows))
			it := &g.Items[ii]
			ex := it.extra()
			h := itemPitch + ex // a wrapped item is taller by its extra lines
			// Folding, the item stays centered in its shrinking slot.
			rows = append(rows, row{kind: rowItem, center: cursor + wi*h/2 - ex/2, extra: ex, group: g, item: it})
			if wi > 0 {
				bottom = math.Max(bottom, cursor+wi*h+marginBot)
			}
			cursor += wi * h
			sum += wi
			room += wi * h
		}
		// How far the next group starts: the same gaps as the plain layout
		// at whole steps, blended in between.
		some := math.Min(1, sum)
		gap, emptyGap := groupGap, emptyGroupGap
		if gi+1 < len(l.Groups) && l.Groups[gi+1].part {
			gap, emptyGap = partGap, emptyPartGap
		}
		if g.Title != "" {
			full := firstItemGap - itemPitch + gap
			y += head * (emptyGap + some*(full-emptyGap) + room)
		} else {
			y += some*(gap-itemPitch) + room
		}
	}
	return rows, bottom
}

// stepAt is where the running step's center is in a plan's row, and its
// chart's scale.
func stepAt(rw row) (x, y, k float64, ok bool) {
	n := activeStep(rw.item.blocks)
	if n == nil {
		return 0, 0, 0, false
	}
	for _, b := range rw.item.blocks {
		if b.kind == blockFlow && slices.Contains(b.flow.nodes, n) {
			f := b.flow
			return marginLeft + indent + f.ox + n.x*f.k, rw.center - itemPitch/2 + f.oy + n.y*f.k, f.k, true
		}
	}
	return 0, 0, 0, false
}

// followOffset is the scroll offset, in points, that keeps the first active
// item (or else the first open one) in view with some context above it, and
// the largest offset the content allows in a view viewH points tall.
func followOffset(l *List, viewH float64) (offset, maxOffset float64) {
	rows, contentH := layout(l)
	maxOffset = math.Max(0, contentH-viewH)
	if maxOffset == 0 {
		return 0, 0
	}
	focus := -1.0
	for _, rw := range rows {
		if rw.kind == rowItem && rw.item.Status == StatusActive || rw.kind == rowHeader && rw.group.hidesActive {
			focus = rw.center
			break
		}
		if rw.kind == rowItem && rw.item.kind == kindPlan {
			if _, y, _, ok := stepAt(rw); ok {
				focus = y
				break
			}
		}
	}
	if focus < 0 {
		for _, rw := range rows {
			if rw.kind == rowItem && rw.item.Status != StatusDone && rw.item.kind == kindTask {
				focus = rw.center
				break
			}
		}
	}
	if focus < 0 {
		return 0, maxOffset
	}
	return math.Max(0, math.Min(focus-viewH/3, maxOffset)), maxOffset
}

// Render draws the list into an image of exactly widthPx x heightPx device
// pixels, scrolled down by offset points (clamped to the content).
func (r *renderer) Render(l *List, widthPx, heightPx int, offset float64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, widthPx, heightPx))
	if !r.clear {
		draw.Draw(img, img.Bounds(), image.NewUniform(r.pal.bg), image.Point{}, draw.Src)
	}

	s := r.scale
	r.wrapList(l, float64(widthPx)/s-marginRight)
	rows, contentH := layout(l)
	geo := r.geo
	if len(geo) != len(rows) {
		geo = nil
	} else {
		contentH = r.geoH
	}
	if len(rows) == 0 {
		r.text(img, "No tasks yet", marginLeft+textX, marginTop+baselineOffset, false, r.pal.doneText, 0)
		return img
	}
	viewH := float64(heightPx) / s
	offset = math.Max(0, math.Min(offset, contentH-viewH))

	left := marginLeft
	right := float64(widthPx)/s - marginRight
	for i, rw := range rows {
		center, open := rw.center, 1.0
		if geo != nil {
			center, open = geo[i].center, geo[i].open
		}
		cy := center - offset
		if open <= 0 || cy < -itemPitch-rw.extra || cy > viewH+itemPitch {
			continue
		}
		if open >= 1 {
			r.row(img, i, rw, left, right, cy)
			continue
		}
		// A row folding open or shut: draw it on its own layer, then show
		// the middle of it, as tall as it is open, faded to match.
		top, bot := cy-itemPitch/2, cy+itemPitch/2+rw.extra
		if rw.kind == rowHeader {
			top, bot = cy+dividerOffset-1, cy+14
		}
		band := image.Rect(0, int(math.Floor(top*s)), widthPx, int(math.Ceil(bot*s)))
		if band.Intersect(img.Bounds()).Empty() {
			continue
		}
		layer := image.NewRGBA(band)
		r.row(layer, i, rw, left, right, cy)
		mid, half := (top+bot)/2, (bot-top)/2*open
		clip := image.Rect(0, int(math.Round((mid-half)*s)), widthPx, int(math.Round((mid+half)*s))).Intersect(img.Bounds())
		fade := image.NewUniform(color.Alpha{uint8(math.Round(255 * open * open))})
		draw.DrawMask(img, clip, layer, clip.Min, fade, image.Point{}, draw.Over)
	}
	if c, ok := r.openCard(l, right, contentH); ok {
		r.drawCard(img, c, -offset)
	}
	if g := r.ring; g != nil && g.alpha > 0 {
		r.outline(img, left, right, g.y-offset, g.extra, g.grow, g.alpha)
	}
	if r.empty != "" && r.emptyAlpha > 0 {
		col := premul(r.pal.doneText, r.emptyAlpha)
		r.text(img, r.empty, marginLeft+textX, marginTop+baselineOffset-offset, false, col, 0)
	}
	return img
}

// row draws one row of the list with its center line at cy.
func (r *renderer) row(img *image.RGBA, i int, rw row, left, right, cy float64) {
	if k := rowKey(rw); k != "" && k == r.sel {
		half := 11.0
		if rw.kind == rowHeader {
			half = 13
		}
		r.highlight(img, left, right, cy, half)
	}
	switch rw.kind {
	case rowHeader:
		g := rw.group
		size := titleSize
		if g.part {
			left += indent
			size = fontSize
		} else if i > 0 {
			px := math.Max(1, math.Round(r.scale*0.6)) / r.scale
			r.fillRect(img, left, cy+dividerOffset, right, cy+dividerOffset+px, r.gray(0.12))
		}
		tx := left
		if g.key != "" {
			r.chevron(img, left+5, cy, g.folded)
			tx += indent
		}
		extras := *g
		if isPlanKey(g.key) && rowKey(rw) == r.sel {
			extras.note, extras.short = "enter: open the plan", "enter: open"
		}
		took := r.headerExtras(img, &extras, tx, right, cy)
		q := *r
		q.size = size
		adv, _ := q.textMarked(img, g.Title, tx, cy+baselineOffset, true, r.pal.title, right-tx-took, r.marks[i])
		if g.sub != "" {
			r.text(img, g.sub, tx+adv+9, cy+baselineOffset, false, r.gray(0.55), right-tx-adv-9-took)
		}
	case rowItem:
		left += indent + rw.item.in
		switch rw.item.kind {
		case kindPass:
			r.passRow(img, rw.item, left, right, cy, r.marks[i])
		case kindFile:
			r.fileRow(img, rw.item, left, right, cy, r.marks[i])
		case kindBar:
			r.barRow(img, rw.item, left, right, cy)
		case kindNote:
			r.noteRow(img, rw.item, left, right, cy, r.marks[i])
		case kindPlan:
			r.drawPlan(img, rw.item.blocks, left, cy-itemPitch/2, right-left)
		default:
			r.item(img, rw.item, left, right, cy, r.marks[i])
		}
	}
}

func (r *renderer) item(img *image.RGBA, it *Item, left, right, cy float64, marks []span) {
	bx, by := left+boxCenter-boxSize/2, cy-boxSize/2
	box := roundRect(bx, by, bx+boxSize, by+boxSize, boxRadius)
	hole := roundRect(bx+boxStroke, by+boxStroke, bx+boxSize-boxStroke, by+boxSize-boxStroke, boxRadius-boxStroke)
	switch it.Status {
	case StatusDone:
		r.fillRoundRect(img, bx, by, bx+boxSize, by+boxSize, boxRadius, r.solid(r.pal.good(), 0.18))
		r.checkmark(img, bx, by)
	case StatusActive:
		r.glow(img, itemGlow(left, cy), glowEdge)
		r.fillRoundRect(img, bx, by, bx+boxSize, by+boxSize, boxRadius, r.pal.accent)
	default:
		r.fillRing(img, box, hole, r.pal.box)
	}

	col := r.pal.text
	switch it.Status {
	case StatusDone:
		col = r.pal.doneText
	case StatusActive:
		col = r.pal.ink()
	}
	tx := left + textX
	// The wrapped lines, each with the find highlights that fall in it.
	lines, starts := itemLines(it)
	for i, line := range lines {
		a := starts[i]
		var lm []span
		for _, m := range marks {
			s, e := max(m.start, a), min(m.end, a+len(line))
			if s < e {
				lm = append(lm, span{s - a, e - a, m.current})
			}
		}
		r.textMarked(img, line, tx, cy+baselineOffset+float64(i)*lineH, it.Status == StatusActive, col, 0, lm)
	}
	if it.Status == StatusActive && r.dots {
		r.workDots(img, r.itemDots(it), cy+it.textExtra(), 3, r.pal.ink())
	}
}

// --- text ---------------------------------------------------------------

// text draws s with its baseline at (x, y) points, truncating with an
// ellipsis to fit maxW when maxW > 0. It returns the drawn advance in points.
func (r *renderer) text(img *image.RGBA, s string, x, y float64, bold bool, col color.RGBA, maxW float64) (float64, bool) {
	return r.textMarked(img, s, x, y, bold, col, maxW, nil)
}

// textMarked is text with find matches highlighted behind it. marks are
// byte ranges of s; a match cut off by the ellipsis highlights the ellipsis.
// (The current match is marked by an outline around its row, not here.)
func (r *renderer) textMarked(img *image.RGBA, s string, x, y float64, bold bool, col color.RGBA, maxW float64, marks []span) (float64, bool) {
	face := r.fonts.face(bold, r.px())
	track := tracking * r.px()
	s, kept, truncated := r.fit(s, bold, maxW)

	// Highlights, mapped onto the drawn string, filled as one path so
	// neighbors that touch don't darken where they overlap.
	hl := r.path(img)
	for _, m := range marks {
		a, b := min(m.start, kept), min(m.end, kept)
		if truncated && m.end > kept {
			b = len(s) // runs into the ellipsis
		}
		if a >= b {
			continue
		}
		x0 := x + r.measure(face, s[:a], track)/r.scale - 1
		x1 := x + r.measure(face, s[:b], track)/r.scale + 1
		cy := y - baselineOffset
		hl.poly(roundRect(x0, cy-9, x1, cy+9, 3))
	}
	hl.fill(r.tint(0.38))

	src := image.NewUniform(col)
	dot := fixed.Point26_6{X: fixed.Int26_6(x * r.scale * 64), Y: fixed.Int26_6(math.Round(y*r.scale) * 64)}
	start := dot.X
	prev := rune(-1)
	for _, c := range s {
		if prev >= 0 {
			dot.X += face.Kern(prev, c)
		}
		dr, mask, mp, adv, ok := face.Glyph(dot, c)
		if ok {
			draw.DrawMask(img, dr, src, image.Point{}, mask, mp, draw.Over)
		}
		dot.X += adv + fixed.Int26_6(track*64)
		prev = c
	}
	return float64(dot.X-start) / 64 / r.scale, truncated
}

// fit is s as drawn in maxW points (no limit when maxW <= 0): cut with an
// ellipsis if it's too long. kept is how many bytes of s come before the
// ellipsis.
func (r *renderer) fit(s string, bold bool, maxW float64) (shown string, kept int, truncated bool) {
	s = strings.ReplaceAll(s, "\t", " ") // fonts have no tab glyph
	face := r.fonts.face(bold, r.px())
	track := tracking * r.px()
	if maxW <= 0 || r.measure(face, s, track) <= maxW*r.scale {
		return s, len(s), false
	}
	const ell = "…"
	for len(s) > 0 {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
		if r.measure(face, trimRight(s)+ell, track) <= maxW*r.scale {
			break
		}
	}
	s = trimRight(s)
	return s + ell, len(s), true
}

// textWidth is how wide fit's text is drawn, in points.
func (r *renderer) textWidth(s string, bold bool, maxW float64) float64 {
	shown, _, _ := r.fit(s, bold, maxW)
	return r.measure(r.fonts.face(bold, r.px()), shown, tracking*r.px()) / r.scale
}

func (r *renderer) measure(face font.Face, s string, track float64) float64 {
	var w fixed.Int26_6
	prev := rune(-1)
	for _, c := range s {
		if prev >= 0 {
			w += face.Kern(prev, c)
		}
		adv, _ := face.GlyphAdvance(c)
		w += adv + fixed.Int26_6(track*64)
		prev = c
	}
	return float64(w) / 64
}

func trimRight(s string) string {
	for len(s) > 0 {
		c, size := utf8.DecodeLastRuneInString(s)
		if c != ' ' && c != ',' && c != '.' && c != ';' && c != ':' && c != '-' {
			break
		}
		s = s[:len(s)-size]
	}
	return s
}

// --- shapes -------------------------------------------------------------

// pathBuilder collects polygons in points and fills them at the renderer's
// scale. The rasterizer covers only the polygons' bounding box: one the size
// of the whole image made every 12pt checkbox cost a full-image pass.
type pathBuilder struct {
	r     *renderer
	img   *image.RGBA
	polys [][][2]float32 // in device pixels
}

func (r *renderer) path(img *image.RGBA) *pathBuilder {
	return &pathBuilder{r: r, img: img}
}

func (p *pathBuilder) poly(pts [][2]float64) {
	s := p.r.scale
	px := make([][2]float32, len(pts))
	for i, pt := range pts {
		px[i] = [2]float32{float32(pt[0] * s), float32(pt[1] * s)}
	}
	p.polys = append(p.polys, px)
}

func (p *pathBuilder) fill(col color.RGBA) { p.fillWith(image.NewUniform(col)) }

func (p *pathBuilder) fillWith(src image.Image) {
	if len(p.polys) == 0 {
		return
	}
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, poly := range p.polys {
		for _, pt := range poly {
			minX, maxX = min(minX, pt[0]), max(maxX, pt[0])
			minY, maxY = min(minY, pt[1]), max(maxY, pt[1])
		}
	}
	box := image.Rect(
		int(math.Floor(float64(minX))), int(math.Floor(float64(minY))),
		int(math.Ceil(float64(maxX))), int(math.Ceil(float64(maxY))),
	).Intersect(p.img.Bounds())
	if box.Empty() {
		return
	}
	// The rasterizer's origin lands on box.Min in the image.
	ras := vector.NewRasterizer(box.Dx(), box.Dy())
	ox, oy := float32(box.Min.X), float32(box.Min.Y)
	for _, poly := range p.polys {
		ras.MoveTo(poly[0][0]-ox, poly[0][1]-oy)
		for _, pt := range poly[1:] {
			ras.LineTo(pt[0]-ox, pt[1]-oy)
		}
		ras.ClosePath()
	}
	ras.Draw(p.img, box, src, image.Point{})
}

// arc appends points along a clockwise arc (screen coordinates) from a0 to a1 radians.
func arc(pts [][2]float64, cx, cy, rad, a0, a1 float64) [][2]float64 {
	n := int(math.Max(4, math.Ceil(math.Abs(a1-a0)*rad*4)))
	for i := 0; i <= n; i++ {
		a := a0 + (a1-a0)*float64(i)/float64(n)
		pts = append(pts, [2]float64{cx + rad*math.Cos(a), cy + rad*math.Sin(a)})
	}
	return pts
}

func roundRect(x0, y0, x1, y1, rad float64) [][2]float64 {
	rad = math.Max(0, math.Min(rad, math.Min(x1-x0, y1-y0)/2))
	var pts [][2]float64
	pts = arc(pts, x1-rad, y0+rad, rad, -math.Pi/2, 0)
	pts = arc(pts, x1-rad, y1-rad, rad, 0, math.Pi/2)
	pts = arc(pts, x0+rad, y1-rad, rad, math.Pi/2, math.Pi)
	pts = arc(pts, x0+rad, y0+rad, rad, math.Pi, 3*math.Pi/2)
	return pts
}

func (r *renderer) fillRoundRect(img *image.RGBA, x0, y0, x1, y1, rad float64, col color.RGBA) {
	p := r.path(img)
	p.poly(roundRect(x0, y0, x1, y1, rad))
	p.fill(col)
}

func (r *renderer) fillRect(img *image.RGBA, x0, y0, x1, y1 float64, col color.RGBA) {
	p := r.path(img)
	p.poly([][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}})
	p.fill(col)
}

// outline rings the row centered at cy in the accent: the find match that
// n / N are on. grow points it out past the row on every side, and alpha
// fades it, for when it settles in.
func (r *renderer) outline(img *image.RGBA, left, right, cy, extra, grow, alpha float64) {
	const w = 1.5
	x0, y0 := left-activeInset-grow, cy-itemPitch/2+2-grow
	x1, y1 := right+activeInset+grow, cy+itemPitch/2-2+extra+grow
	inner := roundRect(x0+w, y0+w, x1-w, y1-w, 6+grow-w)
	for i, j := 0, len(inner)-1; i < j; i, j = i+1, j-1 {
		inner[i], inner[j] = inner[j], inner[i] // the other way round makes a hole
	}
	p := r.path(img)
	p.poly(roundRect(x0, y0, x1, y1, 6+grow))
	p.poly(inner)
	a := r.pal.accent
	p.fillWith(image.NewUniform(color.NRGBA{a.R, a.G, a.B, uint8(math.Round(255 * math.Max(0, math.Min(1, alpha))))}))
}

func (r *renderer) fillCircle(img *image.RGBA, cx, cy, rad float64, col color.RGBA) {
	p := r.path(img)
	p.poly(arc(nil, cx, cy, rad, 0, 2*math.Pi))
	p.fill(col)
}

// groupKeys names each group so its fold can be followed across
// reloads: its title, and which of the groups with that title it is.
func groupKeys(l *List) map[*Group]string {
	keys := map[*Group]string{}
	seen := map[string]int{}
	for gi := range l.Groups {
		g := &l.Groups[gi]
		keys[g] = fmt.Sprint(g.Title, "\x00", seen[g.Title])
		seen[g.Title]++
	}
	return keys
}

func (r *renderer) checkmark(img *image.RGBA, bx, by float64) {
	// A stroked polyline as a polygon: short leg then long leg.
	pts := [][2]float64{{bx + 3.0, by + 6.2}, {bx + 5.1, by + 8.3}, {bx + 9.0, by + 3.8}}
	const w = 0.75 // half stroke width
	p := r.path(img)
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		dx, dy := b[0]-a[0], b[1]-a[1]
		l := math.Hypot(dx, dy)
		nx, ny := -dy/l*w, dx/l*w
		ex, ey := dx/l*w*0.6, dy/l*w*0.6
		p.poly([][2]float64{
			{a[0] - nx - ex, a[1] - ny - ey}, {b[0] - nx + ex, b[1] - ny + ey},
			{b[0] + nx + ex, b[1] + ny + ey}, {a[0] + nx - ex, a[1] + ny - ey},
		})
	}
	p.fill(r.pal.good())
}
