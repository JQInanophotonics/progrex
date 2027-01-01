package main

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"image"
	"math"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

type viewOptions struct {
	scale float64 // device pixels per point; 0 picks from the cell size
	name  bool    // keep the pane named after the plan
	agent string  // the agent's pane, for the user's notes
}

type winSize struct{ rows, cols, xpix, ypix int }

func getWinSize(fd int) winSize {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil || ws.Row == 0 || ws.Col == 0 {
		return winSize{rows: 24, cols: 80, xpix: 80 * 16, ypix: 24 * 34}
	}
	w := winSize{rows: int(ws.Row), cols: int(ws.Col), xpix: int(ws.Xpixel), ypix: int(ws.Ypixel)}
	if w.xpix == 0 || w.ypix == 0 {
		// No pixel size reported: assume a Retina cell.
		w.xpix, w.ypix = w.cols*16, w.rows*34
	}
	return w
}

func pickScale(flag float64, ws winSize) float64 {
	if flag > 0 {
		return flag
	}
	if v, err := strconv.ParseFloat(os.Getenv("PROGREX_SCALE"), 64); err == nil && v > 0 {
		return v
	}
	// Size the list with the terminal's own text: a 13pt terminal font gives
	// cells about 17pt tall, so 34 px cells mean 2x (a Retina Mac) and a
	// phone's 3x cells come out near 2.5 to 3. Round to half steps so a Mac
	// stays at exactly 2x, where the layout matches the design pixel for pixel.
	return max(1, math.Round(float64(ws.ypix)/float64(ws.rows)/17*2)/2)
}

// viewZoom makes the viewer's text a little smaller than the terminal's.
const viewZoom = 0.7

func viewScale(flag float64, ws winSize) float64 {
	if flag > 0 || os.Getenv("PROGREX_SCALE") != "" {
		return pickScale(flag, ws)
	}
	return max(1, pickScale(flag, ws)*viewZoom)
}

// kittyUpload transmits img as image id without placing it.
func kittyUpload(w *bufio.Writer, img *image.RGBA, id int) error {
	kittyUploadEncoded(w, encodeImage(img), id)
	return nil
}

// kittyPlace shows the w x h pixel window of image id starting at row y,
// at the top-left cell. Placing again with the same placement ID moves the
// window, which is how the viewer scrolls without re-sending pixels.
//
// The placement is pinned to cols x rows cells, so a client whose cells
// differ in pixels from the size the pty reports (a phone viewing the pane)
// scales it to the grid instead of drawing past the edge. C=1 leaves the
// cursor alone, so a full-height placement never scrolls the screen.
func kittyPlace(w *bufio.Writer, id, y, width, height, cols, rows int) {
	kittyPlaceAt(w, 1, id, y, width, height, cols, rows)
}

// kittyPlaceCell places image id's whole width x height at cell (row, col),
// pinned to cols x rows cells, at z-index z (above the list for z > 0). It
// saves and restores the cursor like kittyPlaceAt.
func kittyPlaceCell(w *bufio.Writer, row, col, id, width, height, cols, rows, z int) {
	fmt.Fprintf(w, "\x1b7\x1b[%d;%dH\x1b_Ga=p,i=%d,p=1,x=0,y=0,w=%d,h=%d,c=%d,r=%d,z=%d,C=1,q=2\x1b\\\x1b8",
		row, col, id, width, height, cols, rows, z)
}

// kittyPlaceAt is kittyPlace with the image's top edge on cell row row
// (1-based). It saves and restores the cursor around the move, so a cursor
// sitting in the find field never visibly leaves it (cursor shaders would
// see it jump).
func kittyPlaceAt(w *bufio.Writer, row, id, y, width, height, cols, rows int) {
	cup := "\x1b[H"
	if row > 1 {
		cup = fmt.Sprintf("\x1b[%d;1H", row)
	}
	fmt.Fprintf(w, "\x1b7%s\x1b_Ga=p,i=%d,p=1,x=0,y=%d,w=%d,h=%d,c=%d,r=%d,C=1,q=2\x1b\\\x1b8",
		cup, id, y, width, height, cols, rows)
}

// kittyUnplace takes an image off the screen and keeps it for later.
func kittyUnplace(w *bufio.Writer, id int) {
	fmt.Fprintf(w, "\x1b_Ga=d,d=i,i=%d,q=2\x1b\\", id)
}

// dotImages is the dots of one running step or item: the cells they go on,
// from 1, where they start in those, and an image for each frame, 0 until it's
// first shown.
type dotImages struct {
	row, col, cols, rows int
	at                   dotSpot
	ids                  [dotFrames]int
}

func kittyDelete(w *bufio.Writer, id int) {
	fmt.Fprintf(w, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)
}

// --- terminal input and colors -------------------------------------------

// readTerminal decodes stdin into key presses and terminal replies.
func readTerminal(events chan<- termEvent) {
	var d keyDecoder
	emit := func(ev termEvent) { events <- ev }
	buf := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			close(events)
			return
		}
		d.feed(buf[:n], emit)
		d.flush(emit)
	}
}

// queryColors asks for the theme's colors. Rex answers BEL-terminated queries.
func queryColors(w *bufio.Writer) {
	var t theme
	for _, s := range t.slots() {
		fmt.Fprintf(w, "\x1b]%s;?\x07", s.osc)
	}
}

// Scroll easing: each frame closes the same share of the remaining distance
// (exponential smoothing). Rapid wheel ticks keep moving the target, so the
// view keeps gliding instead of stepping; a single tick settles in ~150 ms.
const (
	colorPoll   = 250 * time.Millisecond // how often to ask for the theme's colors
	colorSettle = 30 * time.Millisecond  // for the rest of a theme's replies to arrive

	animFrame = 8 * time.Millisecond  // ~120 Hz, a crop move costs a few bytes
	foldFrame = 15 * time.Millisecond // ~60 Hz for frames that are new pictures
	easeTau   = 45 * time.Millisecond
)

// easeToward moves shown toward target for a frame of length dt, snapping
// once it's within half a device pixel. Offsets are in points.
func easeToward(shown, target float64, dt time.Duration, scale float64) float64 {
	k := 1 - math.Exp(-float64(dt)/float64(easeTau))
	shown += (target - shown) * k
	if math.Abs(target-shown)*scale < 0.5 {
		return target
	}
	return shown
}

// activeID is the first active item's ID, or 0.
func activeID(l *List) int {
	if l.active != 0 {
		return l.active
	}
	for _, g := range l.Groups {
		for _, it := range g.Items {
			if it.Status == StatusActive {
				return it.ID
			}
		}
	}
	return 0
}

// textDrag is a selection being made in the plan's text.
type textDrag struct {
	on    bool // the button is down
	unit  int  // 1 letters, 2 words, 3 whole blocks: how many clicks there were
	a, b  int  // what the first press took
	moved bool
	x, y  float64 // where that was
	at    time.Time
	step  string // it's in this step's card, whose text is doc
	doc   planDoc
}

// sendNews is how sending the notes is going.
type sendNews struct {
	said    string
	done    bool
	err     error
	version string
	d       decision
}

func runView(name string, opt viewOptions) error {
	fonts, err := loadFonts()
	if err != nil {
		return err
	}
	path := listPath(name)
	in, out := int(os.Stdin.Fd()), os.Stdout

	if term.IsTerminal(in) {
		old, err := term.MakeRaw(in)
		if err == nil {
			defer term.Restore(in, old)
		}
	}
	events := make(chan termEvent, 64)
	go readTerminal(events)

	w := bufio.NewWriterSize(out, 1<<16)
	// Alternate screen, hidden cursor, color-scheme change reports (2031),
	// mouse reports in SGR form (1000, 1006) so the wheel scrolls the list,
	// bracketed paste (2004), and the kitty keyboard protocol's disambiguate
	// flag (> 1 u) so Command and Option keys reach the find field.
	fmt.Fprint(w, "\x1b[?1049h\x1b[?25l\x1b[H\x1b[2J\x1b[?2031h\x1b[?1002h\x1b[?1006h\x1b[?2004h\x1b[>1u")
	w.Flush()
	defer func() {
		fmt.Fprint(w, "\x1b_Ga=d,d=A,q=2\x1b\\\x1b[<u\x1b[?2004l\x1b[?1016l\x1b[?1006l\x1b[?1002l\x1b[?2031l\x1b[?25h\x1b[?1049l")
		w.Flush()
	}()

	// Every color is the theme's, so wait for it. Rex answers from the app,
	// which may not have attached a new pane yet: keep asking until it does.
	var colors theme
	queryColors(w)
	w.Flush()
	late := time.After(3 * time.Second)
	retry := time.NewTicker(colorPoll)
	for !colors.known() {
		select {
		case ev, open := <-events:
			if !open || ev.key.code == 'q' {
				retry.Stop()
				return nil
			}
			colors.apply(ev.osc)
		case <-retry.C:
			queryColors(w)
			w.Flush()
		case <-late:
			fmt.Fprint(w, "Waiting for the terminal to tell its theme's colors. (q: close)")
			w.Flush()
		}
	}
	retry.Stop()
	fmt.Fprint(w, "\x1b[H\x1b[2J")
	pal := colors.palette()
	_ = writeState(themePath(), []byte(colors.String()+"\n"))
	const clear = true // the pane's own background shows through

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	// The viewer renders the whole list as one tall "sheet" image, uploads it
	// once, and scrolls by moving the placement's window over it. A sheet is
	// re-rendered only when the list, size, or theme changes, or when a very
	// long list scrolls past the part of it that was rendered.
	const maxSheetPx = 8192
	type sheet struct {
		id, top, height int // image ID; first content row and height, in pixels
		gen             int // the row geometry it was drawn with (geoGen)
		valid           bool
	}
	var (
		lastStamp string
		lastSize  winSize
		imgID     = 1
		cur       sheet
		list      = &List{}
		scale     = 1.0

		// Scrolling: the view follows the active item until the user scrolls,
		// and goes back to following when a different item becomes active.
		// target is where the view is heading, in points; shown is where it is.
		// shown eases toward target, so wheel ticks glide instead of jumping.
		follow    = true
		manual    float64 // the target while not following
		target    float64
		shown     float64
		maxOffset float64
		viewH     float64
		anchor    int // the active item when the user started scrolling
		started   bool

		anim     *time.Ticker
		animC    <-chan time.Time // nil while idle
		lastStep time.Time

		find     findState
		findFrom float64 // the view's top when the find started, in points
		bar      sheet   // the find bar's image; valid while it's placed
		listRows int     // rows the list's placement covers, under the bar
		lastFind string  // what the bar last showed, to skip redraws

		// Collapsing: while find is open (and while the list folds back open
		// after it closes) geo says where each row is and how open, and eases
		// toward geoTo. Every frame of that is a fresh image; geoGen counts
		// the changes so the sheet knows when it's stale.
		geo, geoTo []rowGeo
		strips     stripSet // mid-fold frames, sent a band at a time
		// The working dots of what's running: small images over the list,
		// each sent the first time it shows and then only swapped (glow.go).
		dots      []dotImages
		dotsKey   string
		dotsAt    int // which of them shows, from 0; -1 for none
		dotsEpoch = time.Now()
		dotsDraw  *renderer
		lastCell  [2]int      // a cell's size in pixels, when they were made
		sheetImg  *image.RGBA // cur's pixels, to cut the edge fades from
		bands     [2]int      // the faded top and bottom edge images, 0 for none
		shownKey  string      // what's on screen, to skip placing it again
		lastStrip time.Time   // when the last one went out
		stripLook string      // what they showed
		snap      bool        // a saved note: show its row at once
		geoToH    float64
		geoGen    int

		// The find field is terminal text with the real cursor in it.
		field    [3]int     // row, first column, and width in cells last written (1-based)
		cursorAt string     // the cursor's last position sequence, "" while hidden
		park     = "\x1b[H" // where the hidden cursor rests: where it was last seen

		// The current match's outline glides from match to match, and
		// settles in when it appears; ring eases toward ringTo.
		ring, ringTo ringGeo

		// The selected row's rowKey, the changed files of the list's repo,
		// which groups are folded, and whether leaf is open over the window.
		repo, sel  string
		peek       bool   // the selected step's todo is open, on a card
		named      string // the pane's name
		allFiles   []changedFile
		folds      = loadFolds(name)
		foldsStamp int
		filesStamp string
		leafOpen   bool
		repoC      = make(chan string, 8)
		filesC     = make(chan []changedFile)
		leafDone   = make(chan error, 1)

		// The user's notes on the plan, the one being written, and the bar
		// with the buttons that send them.
		rv        = loadReview(name)
		edit      *noteEdit
		rvStamp   int
		waits     bool
		picked    bool   // S was pressed: a letter picks the button
		sending   bool   // a message is on its way to the agent
		said      string // what the bar says instead of the buttons
		saidUntil time.Time
		barWas    string // which bar showed last: find, review or none
		sentC     = make(chan sendNews, 8)
		typed     <-chan time.Time // draws what was typed in a burst
		drag      textDrag
		pixels    pixelMouse

		// "No matching items" fades in as the last rows fold away.
		emptyA, emptyTo float64
	)
	go watchFiles(repoC, filesC)
	// reviewing is what the review's bar shows now.
	reviewing := func() (b reviewBar) {
		if saidUntil.Before(time.Now()) && !sending {
			said = ""
		}
		b = reviewBar{notes: len(rv.Notes), waits: waits, picked: picked, msg: said}
		b.show = !find.open && list.Plan != "" && (waits || len(rv.Notes) > 0 || said != "")
		return b
	}
	startAnim := func() {
		if anim == nil {
			anim = time.NewTicker(animFrame)
			animC = anim.C
			lastStep = time.Now().Add(-animFrame) // the first step moves right away
		}
	}
	stopAnim := func() {
		if anim != nil {
			anim.Stop()
			anim, animC = nil, nil
		}
	}

	// draw brings the screen up to date. It re-renders the sheet only when
	// the list, size, or theme changed, or the view left the rendered part;
	// otherwise it only moves the crop window.
	// The cursor is either showing in the find field (cursorAt) or hidden
	// and parked where it was last seen: the top left cell until find is
	// first used, then the field's last caret position. Cursor shaders track
	// even a hidden cursor from where it last showed, so it must never rest
	// anywhere else.
	//
	// guarded runs out, which moves the cursor and puts it back, as one
	// synchronized update (mode 2026), so the terminal never draws the
	// cursor mid-trip. atHome says out only moves it to the top left: a
	// cursor parked there doesn't move at all. The updates are kept to these
	// few bytes: image uploads stream outside them.
	guarded := func(atHome bool, out func()) {
		if cursorAt == "" && atHome && park == "\x1b[H" {
			out()
			return
		}
		fmt.Fprint(w, "\x1b[?2026h")
		out()
		fmt.Fprint(w, "\x1b[?2026l")
	}
	// dance shows the dots' image for now.
	dance := func() {
		at := int(time.Since(dotsEpoch)*dotFrames/dotCycle) % dotFrames
		if len(dots) == 0 || at == dotsAt {
			return
		}
		for i := range dots {
			d := &dots[i]
			if d.ids[at] != 0 {
				continue
			}
			img := image.NewRGBA(image.Rect(0, 0, d.cols*lastCell[0], d.rows*lastCell[1]))
			q := *dotsDraw
			q.scale *= d.at.k
			col := q.pal.ink()
			if d.at.step {
				col = q.pal.check
			}
			q.workDots(img, d.at.x/d.at.k, d.at.y/d.at.k, at, col)
			d.ids[at] = imgID
			kittyUpload(w, img, imgID)
			imgID++
		}
		fmt.Fprint(w, "\x1b[?2026h")
		for _, d := range dots {
			kittyPlaceCell(w, d.row, d.col, d.ids[at], d.cols*lastCell[0], d.rows*lastCell[1], d.cols, d.rows, 1)
			if dotsAt >= 0 {
				kittyUnplace(w, d.ids[dotsAt])
			}
		}
		fmt.Fprint(w, "\x1b[?2026l")
		dotsAt = at
	}
	drawFrame := func(force bool) {
		stamp := ""
		if st, err := os.Stat(path); err == nil {
			stamp = fmt.Sprint(st.ModTime().UnixNano(), st.Size())
		}
		if st, err := os.Stat(list.Plan); err == nil {
			stamp += fmt.Sprint(" ", st.ModTime().UnixNano())
		}
		stamp += fmt.Sprint(" ", filesStamp, foldsStamp, find.open, rvStamp)
		ws := getWinSize(int(out.Fd()))
		resized := ws != lastSize
		changed := stamp != lastStamp || resized
		// wrap wraps l's items for the pane's width, which layout needs
		// before anything is positioned.
		wrap := func(l *List) bool {
			sc := viewScale(opt.scale, ws)
			widthPx := ws.xpix / ws.cols * ws.cols
			return (&renderer{fonts: fonts, scale: sc}).wrapList(l, float64(widthPx)/sc-marginRight)
		}
		if wrap(list) && geo != nil {
			// The width changed and rows rewrapped: start the rows from rest.
			geoTo, geoToH = geoFor(list, find.vis)
			geo = append([]rowGeo(nil), geoTo...)
			geoGen++
		}
		if stamp != lastStamp {
			if l, err := loadList(path); err == nil {
				if l.Repo != repo {
					repo = l.Repo
					if repo == "off" {
						repoC <- ""
					} else {
						repoC <- repo
					}
				}
				if of := l.Plan + "\n" + paneName(l); rv.Plan != of {
					rv, edit = review{Plan: of}, nil // another plan
				}
				waits = rv.waits(l)
				if folds[waitingKey] = waits; find.open {
					l = withExtras(l, allFiles, nil) // find looks everywhere
					withNotes(l, rv, nil)
				} else {
					l = withExtras(l, allFiles, folds)
					withNotes(l, rv, folds)
				}
				if t := paneName(l); opt.name && t != named {
					named = t
					go namePane(os.Getenv("REX_BLOCK"), t)
				}
				wrap(l) // it needs to know where the words are
				if !hasStop(stops(l), sel) {
					sel = ""
				}
				peek = peek && strings.HasPrefix(sel, "step ")
				if edit != nil && !hasStop(stops(l), edit.key) {
					// The agent took away what it's about: keep what was written.
					rv.put(note{edit.key, edit.about, edit.field.text})
					saveReview(name, rv)
					edit = nil
					rvStamp++
				}
				old, oldGeo := list, geo
				wrap(l)
				list = l
				if find.open {
					// Don't pull the view away from what's being found.
					find.refresh(list)
					anchor = activeID(list)
				}
				// New rows unfold into place: each row starts as open as it
				// was (new ones shut) and eases to where it belongs now.
				geoTo, geoToH = geoFor(list, find.vis)
				var from []rowGeo
				if started {
					from = arrivalGeo(old, oldGeo, list)
				}
				if snap {
					from, snap = nil, false
				}
				if from != nil && !slices.Equal(from, geoTo) {
					geo = from
					startAnim()
				} else if geo != nil {
					geo = append([]rowGeo(nil), geoTo...)
					if !find.open {
						geo = nil
					}
				}
				geoGen++
				if !find.open && !follow && activeID(list) != anchor {
					follow = true
				}
			} // A bad write keeps the last good list on screen.
		}
		lastStamp, lastSize = stamp, ws

		// Whole cells only, so the image is exactly the grid it's pinned to.
		// The find bar takes whole rows at the bottom, and the list's view
		// shrinks above it so nothing hides underneath.
		cellW, cellH := ws.xpix/ws.cols, ws.ypix/ws.rows
		scale = viewScale(opt.scale, ws)
		barRows := 0
		if find.open && ws.rows > 1 {
			barRows = max(1, min(ws.rows-1, int(math.Round(findBarPt*scale/float64(cellH)))))
		}
		rb := reviewing()
		if rb.show && ws.rows > 6 {
			barRows = max(2, int(math.Round(reviewBarPt*scale/float64(cellH))))
		} else {
			rb.show = false
		}
		rows := ws.rows - barRows
		if rows != listRows {
			changed, listRows = true, rows
		}
		widthPx, viewPx := cellW*ws.cols, cellH*rows
		viewH = float64(viewPx) / scale
		followTo, maxOff := followOffset(list, viewH)
		if waits {
			followTo = 0 // it's read from the top
		}
		maxOffset = maxOff
		contentH := 0.0
		if geo != nil {
			// Room for wherever the rows are and wherever they're going.
			contentH = math.Max(geoHeight(geo), geoToH)
			maxOffset = math.Max(0, contentH-viewH)
		}
		// Point the outline at the current match, where that row is now.
		m, ok := find.current()
		if rows, _ := layout(list); ok && m.row < len(rows) && rows[m.row].kind == rowItem && rows[m.row].item.kind == kindPlan {
			ok = false // its words are highlighted; a frame around all of it says nothing
		}
		if find.open && ok {
			y, ex := 0.0, 0.0
			if rows, _ := layout(list); m.row < len(rows) {
				y, ex = rows[m.row].center, rows[m.row].extra
			}
			if geo != nil {
				y = geo[m.row].center
			}
			if ring.alpha == 0 {
				ring = ringGeo{y: y, grow: ringGrow, extra: ex} // appearing: start out wide and faint
			}
			ringTo = ringGeo{y: y, alpha: 1, extra: ex}
		} else {
			ringTo = ringGeo{y: ring.y, grow: ring.grow}
		}
		if ring != ringTo {
			startAnim()
		}
		emptyTo = 0
		if find.open && strings.TrimSpace(find.query) != "" && len(find.matches) == 0 {
			// Wait until the rows have nearly gone, so it doesn't land on them.
			most := 0.0
			for _, g := range geo {
				most = math.Max(most, g.open)
			}
			if most < 0.25 {
				emptyTo = 1
			}
		}
		if emptyA != emptyTo {
			startAnim()
		}
		moving := geo != nil && !slices.Equal(geo, geoTo) || ring != ringTo || emptyA != emptyTo
		if follow {
			target = followTo
		} else {
			manual = math.Max(0, math.Min(manual, maxOffset))
			target = manual
		}
		if !started || resized {
			shown = target // nothing to glide from
			started = true
		}
		shown = math.Max(0, math.Min(shown, maxOffset))
		if shown != target {
			startAnim()
		}
		offsetPx := int(math.Round(shown * scale))

		newRenderer := func() *renderer {
			r := &renderer{fonts: fonts, scale: scale, pal: pal, sel: sel, peek: peek, marks: find.spans(), geo: geo, geoH: contentH, clear: clear, edit: edit, waits: waits}
			r.number(rv.Notes)
			if ring.alpha > 0 {
				g := ring
				r.ring = &g
			}
			if find.open {
				r.words = strings.Fields(strings.ToLower(find.query))
			}
			r.empty, r.emptyAlpha = "No matching items", emptyA
			return r
		}
		if geo == nil {
			_, contentH = layout(list)
		}
		still := shown == target && !find.open && !resized && (waits || edit != nil || isLetters(sel))
		look := fmt.Sprint(geoGen, offsetPx, widthPx, viewPx, pal, clear)
		if moving && !force && time.Since(lastStrip) < foldFrame {
			// The easing runs every animFrame, but a fresh picture goes out
			// at most every foldFrame: decoding them is the terminal's cost.
		} else if still && !moving && !force && !changed && strips.active() && look == stripLook {
			// It's what's there.
		} else if moving || still {
			// Mid-fold, or while the user reviews the plan: the view as strips,
			// sending only the ones that changed.
			if stripLook = look; force {
				strips.key = "" // all of them again
			}
			lastStrip = time.Now()
			img := newRenderer().Render(list, widthPx, viewPx, float64(offsetPx)/scale)
			if fr := fadeRowsFor(scale, cellH, rows); fr > 0 && maxOffset > 0 {
				top, bot := edgeFades(offsetPx, int(math.Round(maxOffset*scale)), fr*cellH)
				fadeRows(img, 0, fr*cellH, true, top, clear, pal.bg)
				fadeRows(img, viewPx-fr*cellH, fr*cellH, false, bot, clear, pal.bg)
			}
			todo := strips.changedStrips(img, cellH, rows, fmt.Sprint(widthPx, cellH, ws.cols, rows))
			ids := make([]int, len(todo))
			for i, st := range todo {
				ids[i] = imgID
				imgID++
				kittyUploadEncoded(w, st.enc, ids[i])
			}
			// Swap them in at once: place the new, drop what they replace.
			fmt.Fprint(w, "\x1b[?2026h")
			for i, st := range todo {
				kittyPlaceAt(w, st.row, ids[i], 0, widthPx, st.h, ws.cols, st.rows)
				if old := strips.ids[st.k]; old != 0 {
					kittyDelete(w, old)
				}
				strips.ids[st.k], strips.pix[st.k] = ids[i], st.px
			}
			for _, id := range append(strips.stale, bands[:]...) {
				if id != 0 {
					kittyDelete(w, id)
				}
			}
			strips.stale, bands, shownKey = nil, [2]int{}, ""
			if cur.valid {
				kittyDelete(w, cur.id)
				cur = sheet{}
			}
			fmt.Fprint(w, "\x1b[?2026l")
		} else {
			replaced := 0 // a sheet this one replaces, to drop once it's placed
			if force || changed || !cur.valid || cur.gen != geoGen || offsetPx < cur.top || offsetPx+viewPx > cur.top+cur.height {
				contentPx := int(math.Ceil(contentH * scale))
				height := max(viewPx, min(contentPx, maxSheetPx))
				top := 0
				if contentPx > height {
					// Center the view in the rendered part of a very long list.
					top = max(0, min(offsetPx-(height-viewPx)/2, contentPx-height))
				}
				img := newRenderer().Render(list, widthPx, height, float64(top)/scale)
				next := sheet{id: imgID, top: top, height: height, gen: geoGen, valid: true}
				imgID++
				if err := kittyUpload(w, img, next.id); err != nil {
					return
				}
				if cur.valid {
					replaced = cur.id
				}
				cur, sheetImg = next, img
			}

			// Put the sheet's crop on screen, with faded edges cut from it
			// where there's more to scroll to. Unless it's what's there.
			sy := offsetPx - cur.top
			fr := 0
			if maxOffset > 0 {
				fr = fadeRowsFor(scale, cellH, rows)
			}
			fadePx := fr * cellH
			top, bot := 0.0, 0.0
			if fr > 0 {
				top, bot = edgeFades(offsetPx, int(math.Round(maxOffset*scale)), fadePx)
			}
			key := fmt.Sprint(cur.id, sy, fr, top, bot, rows, widthPx, ws.cols)
			leftovers := strips.active() || len(strips.stale) > 0
			if replaced != 0 || force || leftovers || key != shownKey {
				shownKey = key
				var next [2]int
				if fr > 0 {
					edges := []*image.RGBA{
						fadeBand(sheetImg, sy, fadePx, true, top, clear, pal.bg),
						fadeBand(sheetImg, sy+viewPx-fadePx, fadePx, false, bot, clear, pal.bg),
					}
					for i, e := range edges {
						next[i] = imgID
						imgID++
						kittyUpload(w, e, next[i])
					}
				}
				old := append([]int{replaced}, bands[:]...)
				old = append(old, strips.ids...)
				old = append(old, strips.stale...)
				place := func() {
					if fr > 0 {
						kittyPlaceAt(w, 1+fr, cur.id, sy+fadePx, widthPx, viewPx-2*fadePx, ws.cols, rows-2*fr)
						kittyPlaceAt(w, 1, next[0], 0, widthPx, fadePx, ws.cols, fr)
						kittyPlaceAt(w, rows-fr+1, next[1], 0, widthPx, fadePx, ws.cols, fr)
					} else {
						kittyPlace(w, cur.id, sy, widthPx, viewPx, ws.cols, rows)
					}
					// Then drop what that replaced, so nothing flashes.
					for _, id := range old {
						if id != 0 {
							kittyDelete(w, id)
						}
					}
				}
				if fr == 0 && replaced == 0 && !leftovers && bands == [2]int{} {
					guarded(true, place) // only the crop moved
				} else {
					fmt.Fprint(w, "\x1b[?2026h") // the parts change together
					place()
					fmt.Fprint(w, "\x1b[?2026l")
				}
				bands, strips = next, stripSet{}
			}
		}

		// The working dots go over the list, wherever it has scrolled to.
		var want []dotSpot
		measure := &renderer{fonts: fonts, scale: scale, pal: pal}
		rws, listH := layout(list)
		measure.sel, measure.peek = sel, peek
		over, carded := measure.openCard(list, float64(widthPx)/scale-marginRight, listH)
		measure.edit = edit
		if c, ok := measure.noteCard(list, float64(widthPx)/scale-marginRight, listH); ok {
			over, carded = c, true
		}
		for i, rw := range rws {
			d, ok := measure.rowDots(rw)
			if geo != nil && len(geo) == len(rws) {
				ok = ok && geo[i].open >= 1
				d.y += geo[i].center - rw.center
			}
			if ok && !(carded && over.covers(d.x, d.y, dotsW)) {
				want = append(want, d)
			}
		}
		for i := range over.items {
			if it := &over.items[i]; it.Status == StatusActive {
				want = append(want, dotSpot{measure.itemDots(it), over.rows[i] + it.textExtra(), 1, false})
			}
		}
		fadeR := 0
		if maxOffset > 0 {
			fadeR = fadeRowsFor(scale, cellH, rows)
		}
		if key := fmt.Sprint(want, offsetPx, fadeR, pal, scale, ws, rows); force || key != dotsKey {
			dotsKey = key
			old := dots
			dots, dotsAt = nil, -1
			dotsDraw = &renderer{fonts: fonts, scale: scale, pal: pal, clear: true}
			lastCell = [2]int{cellW, cellH}
			for _, d := range want {
				d.y -= float64(offsetPx) / scale
				up, down := (dotJump+dotSize/2)*d.k, (dotJump/3+dotSize/2)*d.k
				c0, c1 := max(0, int(d.x*scale)/cellW), min(ws.cols, int((d.x+dotsW*d.k)*scale)/cellW+1)
				r0, r1 := int(math.Floor((d.y-up)*scale/float64(cellH))), int(math.Floor((d.y+down)*scale/float64(cellH)))+1
				if c1 <= c0 || r0 < fadeR || r1 > rows-fadeR {
					continue // off screen, or in a faded edge
				}
				d.x, d.y = d.x-float64(c0*cellW)/scale, d.y-float64(r0*cellH)/scale
				dots = append(dots, dotImages{row: r0 + 1, col: c0 + 1, cols: c1 - c0, rows: r1 - r0, at: d})
			}
			dance()
			for _, d := range old {
				for _, id := range d.ids {
					if id != 0 {
						kittyDelete(w, id)
					}
				}
			}
		}

		// The find bar is its own small image, redrawn when what it shows changes.
		// It sits on the bar's second-last row, with the drawn magnifier and count
		// centered on that row around it.
		e := &find.edit
		barKey := fmt.Sprint(find.input, e.text, e.cur, e.anchor, find.status(), pal, ws, barRows)
		clearField := func() {
			if field[2] > 0 {
				fmt.Fprintf(w, "\x1b[%d;%dH\x1b[0m%s", field[0], field[1], strings.Repeat(" ", field[2]))
				field = [3]int{}
			}
		}
		now := "none"
		if find.open {
			now = "find"
		} else if rb.show {
			now = "review"
			barKey = fmt.Sprint(rb, pal, ws, barRows)
		}
		if barWas == "find" && now == "review" {
			fmt.Fprint(w, "\x1b[?2026h\x1b[?25l")
			cursorAt = ""
			clearField()
			fmt.Fprint(w, park, "\x1b[?2026l")
		}
		if now != barWas {
			lastFind, barWas = "", now
		}
		switch {
		case rb.show && (force || changed || !bar.valid || barKey != lastFind):
			r := &renderer{fonts: fonts, scale: scale, pal: pal, clear: clear}
			next := sheet{id: imgID, height: cellH * barRows, valid: true}
			imgID++
			if err := kittyUpload(w, r.drawReviewBar(rb, widthPx, cellH*barRows), next.id); err == nil {
				guarded(false, func() { kittyPlaceAt(w, rows+1, next.id, 0, widthPx, cellH*barRows, ws.cols, barRows) })
				if bar.valid {
					kittyDelete(w, bar.id)
				}
				bar = next
			}
		case rb.show:
		case barRows > 0 && (force || changed || !bar.valid || barKey != lastFind):
			r := &renderer{fonts: fonts, scale: scale, pal: pal, clear: clear}
			barPx := cellH * barRows
			textRow := rows + max(1, barRows-1)                                   // a row up from the bottom when there's room
			col0 := int(math.Ceil((marginLeft + textX) * scale / float64(cellW))) // 0-based
			cy := (float64((textRow-rows-1)*cellH) + float64(cellH)/2) / scale
			img, end := r.findBar(&find, widthPx, barPx, cy, float64(col0*cellW)/scale)
			next := sheet{id: imgID, height: barPx, valid: true}
			imgID++
			if err := kittyUpload(w, img, next.id); err == nil {
				guarded(false, func() { kittyPlaceAt(w, rows+1, next.id, 0, widthPx, barPx, ws.cols, barRows) })
				if bar.valid {
					kittyDelete(w, bar.id)
				}
				bar = next
			}
			width := max(0, int(math.Floor(end*scale/float64(cellW)))-col0)
			// Rewriting the field walks the cursor along its row: keep that
			// out of sight too.
			fmt.Fprint(w, "\x1b[?2026h")
			clearField()
			runs, caret := e.layout(width, find.input)
			fmt.Fprintf(w, "\x1b[%d;%dH\x1b[0m%s\x1b[%d;%dH", textRow, col0+1, strings.Repeat(" ", width), textRow, col0+1)
			for _, run := range runs {
				switch {
				case run.placeholder:
					c := pal.doneText
					fmt.Fprintf(w, "\x1b[38;2;%d;%d;%dm", c.R, c.G, c.B)
				case run.selected:
					c := mix(pal.accent, pal.bg, 0.6)
					fmt.Fprintf(w, "\x1b[48;2;%d;%d;%dm", c.R, c.G, c.B)
				}
				fmt.Fprint(w, run.text, "\x1b[0m")
			}
			field = [3]int{textRow, col0 + 1, width}
			cursorAt = "" // writing moved it: put it back below
			if find.input {
				cursorAt = fmt.Sprintf("\x1b[%d;%dH", textRow, col0+1+caret)
				park = cursorAt
				fmt.Fprint(w, cursorAt, "\x1b[?25h")
			} else {
				fmt.Fprint(w, "\x1b[?25l", park) // hidden: park it where it was seen
			}
			fmt.Fprint(w, "\x1b[?2026l")
		case barRows == 0 && bar.valid:
			kittyDelete(w, bar.id)
			bar = sheet{}
			fmt.Fprint(w, "\x1b[?2026h\x1b[?25l") // hide it before clearing walks it along the row
			cursorAt = ""
			clearField()
			fmt.Fprint(w, park, "\x1b[?2026l") // and park it where it was seen
		}
		lastFind = barKey
	}
	draw := func(force bool) {
		drawFrame(force)
		w.Flush()
	}

	// step advances the glide and the fold by one frame and redraws.
	step := func(now time.Time) {
		dt := now.Sub(lastStep)
		shown = easeToward(shown, target, dt, scale)
		lastStep = now
		settled := true
		if geo != nil && !slices.Equal(geo, geoTo) {
			settled = easeGeo(list, geo, geoTo, dt)
			geoGen++
		}
		if ring != ringTo {
			ring = easeRing(ring, ringTo, dt, scale)
			geoGen++
			settled = settled && ring == ringTo
		}
		if emptyA != emptyTo {
			emptyA = easeRingBy(ringGeo{alpha: emptyA}, ringGeo{alpha: emptyTo}, dt, scale, collapseTau).alpha
			geoGen++
			settled = settled && emptyA == emptyTo
		}
		if settled && geo != nil && !find.open {
			geo = nil // fully open again: back to the plain layout
			geoGen++
		}
		if shown == target && settled {
			stopAnim()
		}
		draw(false)
	}
	// refold points the rows at find's current filter and starts them moving.
	refold := func() {
		geoTo, geoToH = geoFor(list, find.vis)
		if len(geo) != len(geoTo) {
			geo = append([]rowGeo(nil), geoTo...)
			geoGen++
		}
		if !slices.Equal(geo, geoTo) {
			startAnim()
		}
	}
	// scrollTo glides the view to offset, as if the user had scrolled there.
	scrollTo := func(offset float64) {
		if follow {
			follow, anchor = false, activeID(list)
		}
		manual = math.Max(0, offset)
		target = manual
		if shown != target {
			startAnim()
		}
	}

	// scrollBy moves the target and stops following the active item. The
	// first frame of the glide is drawn right away, so input never waits.
	scrollBy := func(k scrollKind) {
		if follow {
			follow, manual, anchor = false, target, activeID(list)
		}
		page := math.Max(itemPitch, viewH-2*itemPitch)
		switch k {
		case wheelUp:
			manual -= itemPitch / 2
		case wheelDown:
			manual += itemPitch / 2
		case lineUp:
			manual -= itemPitch
		case lineDown:
			manual += itemPitch
		case pageUp:
			manual -= page
		case pageDown:
			manual += page
		case halfUp:
			manual -= viewH / 2
		case halfDown:
			manual += viewH / 2
		case scrollTop:
			manual = 0
		case scrollBottom:
			manual = maxOffset
		}
		manual = math.Max(0, math.Min(manual, maxOffset))
		target = manual
		if shown != target {
			idle := anim == nil
			startAnim()
			if idle {
				step(time.Now())
			}
		}
	}

	// reveal scrolls the current match into view if it isn't already.
	reveal := func() {
		if len(find.matches) == 0 {
			return
		}
		c := geoTo[find.matches[find.cur].row].center // where it's going to be
		if c >= target+itemPitch && c <= target+viewH-itemPitch {
			return
		}
		scrollTo(math.Min(c-viewH/3, math.Max(0, geoToH-viewH)))
	}
	// closeFind folds the whole list back open and keeps the match that was
	// current in view, so Esc lands you on what you found, in context.
	closeFind := func() {
		m, ok := find.current()
		if ok {
			// What was found stays in view: unfold its group.
			if rows, _ := layout(list); m.row < len(rows) {
				g := rows[m.row].group
				for _, k := range []string{g.key, todoKey} {
					if isFolded(folds, k) && (k == g.key || g.part) {
						folds[k] = false
						saveFolds(name, folds)
						foldsStamp++
					}
				}
			}
		}
		find = findState{}
		refold()
		draw(true) // the bar's rows go back to the list first
		// Folding groups again moves the rows, so look the match up.
		rows, h := layout(list)
		i := slices.IndexFunc(rows, func(rw row) bool {
			if m.itemID != 0 {
				return rw.kind == rowItem && rw.item.ID == m.itemID
			}
			return rw.kind == rowHeader && rw.group.Title == m.title
		})
		if ok && i >= 0 {
			scrollTo(math.Max(0, math.Min(rows[i].center-viewH/3, h-viewH)))
		} else {
			scrollTo(findFrom)
		}
		draw(false)
	}
	// queried re-folds after the query changed and heads for the top.
	queried := func() {
		refold()
		if strings.TrimSpace(find.query) == "" {
			scrollTo(findFrom)
		} else {
			scrollTo(0)
		}
		draw(true)
		reveal()
	}
	findStep := func(d int) {
		find.step(d)
		draw(true)
		reveal()
	}
	// edited re-runs the find after the field's text changed.
	edited := func() {
		find.setQuery(list, find.edit.text)
		queried()
	}
	// findKey handles a key while typing into the find bar. The field takes
	// what it can; the rest steer the find.
	findKey := func(k keyPress) {
		switch {
		case k.is(keyEscape, 0) || k.is('c', modCtrl) || k.is('g', modCtrl):
			closeFind()
			return
		case k.is(keyEnter, 0):
			if strings.TrimSpace(find.edit.text) == "" {
				closeFind()
				return
			}
			find.input = false
			draw(true)
			return
		case k.is(keyUp, 0) || k.is('p', modCtrl):
			findStep(-1)
			return
		case k.is(keyDown, 0) || k.is('n', modCtrl):
			findStep(1)
			return
		}
		res := find.edit.handle(k)
		if res.copy != "" {
			// OSC 52 puts it on the clipboard of the machine you're looking from.
			fmt.Fprintf(w, "\x1b]52;c;%s\x07", base64.StdEncoding.EncodeToString([]byte(res.copy)))
		}
		switch {
		case res.edited:
			edited()
		case res.handled:
			draw(false) // the caret or selection moved
		}
	}
	startFind := func() {
		if find.open {
			// Back into the field with the query selected, like Command-F
			// in a Mac app: type to replace it, or arrow to edit it.
			find.input = true
			find.edit.anchor, find.edit.cur = 0, len(find.edit.text)
			draw(true)
			return
		}
		findFrom, peek, picked = shown, false, false
		find = findState{open: true, input: true}
		refold()
		draw(true)
	}

	// openCard is the card that's showing, if one is.
	openCard := func() (card, bool) {
		_, h := layout(list)
		r := &renderer{fonts: fonts, scale: scale, sel: sel, peek: peek}
		return r.openCard(list, float64(lastSize.xpix/lastSize.cols*lastSize.cols)/scale-marginRight, h)
	}
	// showCard scrolls the selected step and its open card into view.
	showCard := func() {
		c, ok := openCard()
		if !ok {
			return
		}
		all := stops(list)
		st := all[slices.IndexFunc(all, func(s stop) bool { return s.key == sel })]
		top, bottom := math.Min(c.y0, st.y-st.half)-fadePt, math.Max(c.y1+11, st.y+st.half)+fadePt
		if bottom > target+viewH {
			scrollTo(math.Min(top, bottom-viewH))
		}
		if top < target {
			scrollTo(math.Max(0, top))
		}
	}
	// say puts a message in the review's bar for a while.
	say := func(s string, long time.Duration) {
		said, saidUntil = s, time.Now().Add(long)
		draw(false)
	}
	// showNote scrolls the note being written into view.
	showNote := func() {
		_, h := layout(list)
		r := &renderer{fonts: fonts, scale: scale, edit: edit}
		c, ok := r.noteCard(list, float64(lastSize.xpix/lastSize.cols*lastSize.cols)/scale-marginRight, h)
		if !ok {
			return
		}
		if c.y1+14+fadePt > target+viewH {
			scrollTo(c.y1 + 14 + fadePt - viewH)
		}
		if c.y0-fadePt < target {
			scrollTo(math.Max(0, c.y0-fadePt))
		}
	}
	// comment starts a note about a stop, or opens the one that's there.
	comment := func(st stop) {
		if !st.notable() || sending {
			return
		}
		sel, peek = stepKey(st.key), false
		edit = &noteEdit{key: st.key, about: st.about()}
		if i := rv.at(st.key); i >= 0 {
			edit.field.text = rv.Notes[i].Text
			edit.field.moveTo(len(edit.field.text), false)
		}
		scrollTo(target) // hold still instead of following the active item
		geoGen++
		showNote()
		draw(false)
	}
	// endNote closes the note being written, and keeps it if save is set.
	endNote := func(save bool) {
		if edit == nil {
			return
		}
		if save {
			if rv.put(note{edit.key, edit.about, edit.field.text}); geo == nil {
				snap = true
			}
			if err := saveReview(name, rv); err != nil {
				said, saidUntil = "Not saved: "+err.Error(), time.Now().Add(8*time.Second)
			}
			rvStamp++
		}
		edit = nil
		geoGen++
		draw(false)
	}
	commentSelected := func() {
		if isLetters(sel) {
			if st, ok := findStop(stops(list), sel); ok {
				comment(st)
			}
			return
		}
		for _, st := range stops(list) {
			if st.key == sel || st.item != nil && st.item.kind == kindRemark && sel == "note "+st.item.key {
				if st.item != nil && st.item.kind == kindRemark {
					sel = st.item.key // what it's about, which may be folded away
					if of, ok := findStop(stops(list), sel); ok {
						comment(of)
						return
					}
					say("Unfold what this note is about to change it", 5*time.Second)
					return
				}
				comment(st)
				return
			}
		}
	}
	// noteKey handles a key while writing a note.
	noteKey := func(k keyPress) {
		switch {
		case k.is(keyEnter, 0):
			step, _, inCard := splitCard(edit.key)
			inCard = inCard && strings.TrimSpace(edit.field.text) != ""
			if endNote(true); inCard { // the card stays, for the next one
				if st, ok := findStop(stops(list), step); ok {
					comment(st)
				}
			}
			return
		case k.is(keyEscape, 0) || k.is('c', modCtrl):
			endNote(false)
			return
		}
		res := edit.field.handle(k)
		if res.copy != "" {
			fmt.Fprintf(w, "\x1b]52;c;%s\x07", base64.StdEncoding.EncodeToString([]byte(res.copy)))
		}
		if res.handled {
			geoGen++
			if len(events) > 0 {
				typed = time.After(15 * time.Millisecond)
				return // more was typed already: draw it all at once
			}
			showNote()
			draw(false)
		}
	}
	// decide sends the agent what the user decided, with the notes. They go
	// once the message is in: until then they're still here.
	decide := func(d decision) {
		if picked = false; sending {
			return
		}
		if d != approve && len(rv.Notes) == 0 {
			say("Comment on something first", 4*time.Second)
			return
		}
		agent := agentBlock(opt.agent, name)
		if agent == "" {
			say("Can't tell which pane the agent is in", 8*time.Second)
			return
		}
		all := list
		if l, err := loadList(path); err == nil {
			all = withExtras(l, nil, nil) // the notes can be in what's folded
		}
		right := float64(lastSize.xpix/lastSize.cols*lastSize.cols)/scale - marginRight
		r := &renderer{fonts: fonts, scale: scale}
		r.wrapList(all, right)
		first, notes := rv.message(d, all.Plan, func(n note) (string, string) { return r.where(all, right, n) })
		_ = writeState(sentPath(name), []byte(first+"\n"+notes+"\n"))
		version := planVersion(list.Plan)
		sending, said = true, "Sending"
		go func() {
			for told := false; asking(agent); time.Sleep(time.Second) {
				if !told {
					told = true
					sentC <- sendNews{said: "Waiting: the agent has a question open"}
				}
			}
			sentC <- sendNews{done: true, err: typeMessage(agent, first, notes), version: version, d: d}
		}()
		draw(false)
	}

	// pick selects a stop and brings it into view.
	pick := func(st stop) {
		sel = st.key
		geoGen++
		_, h := layout(list)
		if room := itemPitch + st.half; st.y < target+room || st.y > target+viewH-room {
			scrollTo(math.Max(0, math.Min(st.y-viewH/2, h-viewH)))
		}
		if peek = peek && st.step != nil; peek {
			showCard()
		}
		draw(false)
	}
	// move selects the stop below the selected one, or above it.
	move := func(d int) {
		all := stops(list)
		if len(all) == 0 {
			return
		}
		if i := slices.IndexFunc(all, func(s stop) bool { return s.key == sel }); i >= 0 {
			pick(all[nextStop(all, i, d)])
		} else {
			pick(all[firstStop(all)])
		}
	}
	// aside selects the step beside the selected one.
	aside := func(d int) {
		all := stops(list)
		i := slices.IndexFunc(all, func(s stop) bool { return s.key == sel })
		if j := i + d; i >= 0 && j >= 0 && j < len(all) && all[j].beside(all[i]) {
			pick(all[j])
		}
	}
	// showTitle selects a title and shows as much of its section as fits,
	// down to bottom.
	showTitle := func(st stop, bottom float64) {
		sel, peek = st.key, false
		geoGen++
		_, h := layout(list)
		if top := math.Max(0, st.y-fadePt-itemPitch/2); top < target || bottom > target+viewH {
			scrollTo(math.Max(0, math.Min(top, h-viewH)))
		}
		draw(false)
	}
	// peekAt opens or closes the card of the selected step.
	peekAt := func(open bool) {
		peek = open
		geoGen++
		showCard()
		draw(false)
	}
	// act folds the selected group, opens the step's todo, or opens the
	// file's diff in leaf.
	act := func(st stop) {
		switch {
		case st.step != nil:
			if st.step.opens() {
				peekAt(!peek)
			}
		case st.kind == rowHeader:
			scrollTo(target) // hold still instead of following the active item
			k := st.group.key
			folds[k] = !isFolded(folds, k)
			saveFolds(name, folds)
			foldsStamp++
			draw(false)
		case st.block != nil:
			comment(st)
		case st.item.kind == kindRemark:
			sel = st.key
			commentSelected()
		case leafOpen:
		case st.item.kind == kindFile:
			leafOpen = true
			f, root := st.item.file, repo
			go func() { leafDone <- openDiff(root, f) }()
		}
	}
	actSelected := func() {
		all := stops(list)
		for _, st := range all {
			if st.key == sel {
				act(st)
				return
			}
		}
		if len(all) == 0 {
			return
		}
		st := all[firstStop(all)]
		if pick(st); st.step != nil {
			act(st)
		}
	}
	// onNote says whether a point is on the note being written.
	onNote := func(x, y float64) bool {
		r := &renderer{fonts: fonts, scale: scale, edit: edit}
		_, h := layout(list)
		c, ok := r.noteCard(list, float64(lastSize.xpix/lastSize.cols*lastSize.cols)/scale-marginRight, h)
		return ok && c.covers(x, y, 0)
	}
	// unitAt is what a press with that many clicks takes at a point.
	unitAt := func(d *planDoc, unit int, x, y float64) (a, b int) {
		gap, letter, _ := d.at(x, y)
		switch unit {
		case 2:
			return d.wordOf(letter)
		case 3:
			return d.blockOf(letter)
		}
		return gap, gap
	}
	// cardText is the text of the open card, if a point is on it.
	cardText := func(x, y float64) (d planDoc, step string, ok bool) {
		r := &renderer{fonts: fonts, scale: scale, sel: sel, peek: peek, edit: edit}
		_, h := layout(list)
		c, ok := r.openCard(list, float64(lastSize.xpix/lastSize.cols*lastSize.cols)/scale-marginRight, h)
		if !ok || !c.notable || !c.covers(x, y, 0) || c.field > 0 && y > c.field-4 {
			return d, "", false
		}
		return r.cardDoc(c), c.key, true
	}
	// about makes the card's note about some of its text, or about the step
	// when there's none, and keeps what was written about something else.
	about := func(step, letters string) {
		key := step
		if letters != "" {
			key += cardSep + letters
		}
		if edit != nil && edit.key == key {
			return
		}
		st, ok := findStop(stops(list), key)
		if !ok {
			return
		}
		if edit != nil && strings.TrimSpace(edit.field.text) != "" {
			endNote(true)
		}
		sel, peek = step, false
		edit = &noteEdit{key: key, about: st.about()}
		if i := rv.at(key); i >= 0 {
			edit.field.text = rv.Notes[i].Text
			edit.field.moveTo(len(edit.field.text), false)
		}
		geoGen++
		if len(events) > 0 {
			typed = time.After(5 * time.Millisecond)
		} else {
			draw(false)
		}
	}
	// mouse selects in the plan's text as a text editor does. Letting go of a
	// selection starts a note on it, and a plain click only clears it. It says
	// whether the event was for that.
	mouse := func(ev termEvent) bool {
		if ev.mouse == mouseNone && !ev.click || find.open {
			return ev.mouse != mouseNone
		}
		x, y := ev.x/scale, shown+ev.y/scale
		switch ev.mouse {
		case mouseDown:
			was := drag
			drag = textDrag{x: x, y: y, at: time.Now(), unit: 1}
			if was.unit > 0 && !was.moved && time.Since(was.at) < 450*time.Millisecond && math.Hypot(x-was.x, y-was.y) < 6 {
				drag.unit = was.unit%3 + 1
			}
			if ev.row > listRows || sending {
				return true
			}
			if d, step, ok := cardText(x, y); ok {
				drag.on, drag.step, drag.doc = true, step, d
				drag.a, drag.b = unitAt(&d, drag.unit, x, y)
				if letters := d.key(drag.a, drag.b); letters != "" || edit != nil {
					about(step, letters)
				}
				return true
			}
			if edit != nil && onNote(x, y) {
				return true
			}
			geo = nil // still unfolding: skip to the end of it
			d := docOf(stops(list))
			if _, _, in := d.at(x, y); !in {
				return true
			}
			drag.on = true
			endNote(true)
			scrollTo(target) // hold still
			drag.a, drag.b = unitAt(&d, drag.unit, x, y)
			sel, peek = d.key(drag.a, drag.b), false
			geoGen++
			draw(false)
			return true
		case mouseDrag:
			if !drag.on || !drag.moved && math.Hypot(x-drag.x, y-drag.y) < 2 {
				return true
			}
			d := drag.doc
			if drag.step == "" {
				d = docOf(stops(list))
			} else if now, _, ok := cardText(x, y); ok {
				d = now // the card can have moved
			}
			if near := float64(lastSize.xpix/lastSize.cols) / scale; ev.first && !drag.moved && drag.unit == 1 && math.Hypot(x-drag.x, y-drag.y) < near*0.6 { // more exactly where it started
				drag.a, drag.b = unitAt(&d, 1, x, y)
				drag.x, drag.y = x, y
				return true
			}
			drag.moved = true
			a, b := unitAt(&d, drag.unit, x, y)
			if drag.step != "" {
				if letters := d.key(min(a, drag.a), max(b, drag.b)); letters != "" || edit != nil {
					about(drag.step, letters)
				}
			} else if key := d.key(min(a, drag.a), max(b, drag.b)); key != sel {
				sel = key
				geoGen++
				if len(events) > 0 {
					typed = time.After(5 * time.Millisecond) // the mouse has moved on already
				} else {
					draw(false)
				}
			}
			return true
		}
		if !drag.on {
			return ev.mouse != mouseNone
		}
		drag.on = false
		if drag.step != "" {
			showNote()
			draw(false)
		} else if isLetters(sel) {
			commentSelected()
		}
		return true
	}
	// clicked acts on the row under a click.
	clicked := func(col, row int) {
		x := (float64(col) - 0.5) * float64(lastSize.xpix/lastSize.cols) / scale
		if b := reviewing(); b.show && row > listRows {
			endNote(true)
			b = reviewing()
			r := &renderer{fonts: fonts, scale: scale}
			for _, bt := range r.buttons(b, float64(lastSize.xpix/lastSize.cols*lastSize.cols)/scale-marginRight+activeInset) {
				if x >= bt.x0-2 && x <= bt.x1+2 {
					decide(bt.d)
					return
				}
			}
			return
		}
		if row > listRows {
			return
		}
		if geo != nil && !find.open { // still unfolding: skip to the end of it
			geo = nil
			geoGen++
		}
		if geo != nil {
			return
		}
		was := ""
		if edit != nil { // a click elsewhere keeps what's written
			was = stepKey(edit.key)
			r := &renderer{fonts: fonts, scale: scale, edit: edit}
			_, h := layout(list)
			c, ok := r.noteCard(list, float64(lastSize.xpix/lastSize.cols*lastSize.cols)/scale-marginRight, h)
			if y := shown + (float64(row)-0.5)*float64(lastSize.ypix/lastSize.rows)/scale; ok && c.covers(x, y, 0) {
				return
			}
			endNote(true)
		}
		y := shown + (float64(row)-0.5)*float64(lastSize.ypix/lastSize.rows)/scale
		if c, ok := openCard(); ok && c.covers(x, y, 0) {
			peekAt(false)
			return
		}
		for _, st := range stops(list) {
			half := (itemPitch + rowPad) / 2
			switch {
			case st.step != nil:
				half = st.half
				if math.Abs(st.x-x) > st.step.w/st.step.h*st.half {
					continue
				}
			case st.kind == rowHeader:
				half = itemPitch / 2
			case st.block != nil:
				half = st.half + 3
			case st.item.kind == kindRemark:
				if y > st.y-itemPitch/2 && y < st.y+itemPitch/2+st.extra {
					act(st)
					return
				}
				continue
			}
			if math.Abs(st.y-y) <= half {
				if was != "" && was == st.key { // a second click only closes it
					return
				}
				if st.step != nil && st.notable() && !sending {
					comment(st)
					return
				}
				if st.block != nil {
					return // mouse selects in it
				}
				if st.step != nil {
					open := st.step.opens() && (!peek || sel != st.key)
					pick(st)
					peekAt(open)
					return
				}
				if sel = ""; st.kind == rowItem {
					pick(st) // so it's clear which file the diff is
				}
				act(st)
				return
			}
		}
	}

	// here is the title of the section the selection is in, or else of the
	// one at the top of the view, as an index into titles.
	here := func() (titles []stop, at int, onTitle bool) {
		cur := -1
		_, h := layout(list)
		top := math.Min(target, math.Max(0, h-viewH)) + marginTop + itemPitch
		for _, st := range stops(list) {
			if st.kind == rowHeader {
				if titles = append(titles, st); st.y <= top {
					at = len(titles) - 1
				}
			}
			if st.key == sel && st.y >= target && st.y <= target+viewH {
				cur, onTitle = len(titles)-1, st.kind == rowHeader
			}
		}
		if cur >= 0 {
			at = cur
		}
		return titles, at, onTitle
	}
	// section goes to the next section's title, or back to this one's and then
	// the one before. The parts of Todo aren't sections: j and k go to them.
	section := func(d int) {
		all, in, onTitle := here()
		var titles []stop
		at := 0
		for i, st := range all {
			if st.group.part {
				onTitle = onTitle && i != in
			} else if titles = append(titles, st); i <= in {
				at = len(titles) - 1
			}
		}
		if len(titles) == 0 {
			return
		}
		if d > 0 || onTitle {
			at = max(0, min(at+d, len(titles)-1))
		}
		_, bottom := layout(list)
		if at+1 < len(titles) {
			bottom = titles[at+1].y + dividerOffset
		}
		showTitle(titles[at], bottom)
	}
	// toEnd goes to the first title or the last row.
	toEnd := func(last bool) {
		if all := stops(list); !find.open && len(all) > 0 {
			sel = all[0].key
			if last {
				sel = all[len(all)-1].key
			}
			peek = false
			geoGen++
		}
		if last {
			scrollBy(scrollBottom)
		} else {
			scrollBy(scrollTop)
		}
		draw(false)
	}
	// refolded saves and shows the folds after a change.
	refolded := func() {
		scrollTo(target) // hold still instead of following the active item
		saveFolds(name, folds)
		foldsStamp++
		draw(false)
	}
	foldHere := func(to func(folded bool) bool) {
		titles, at, _ := here()
		if len(titles) == 0 {
			return
		}
		k := titles[at].group.key
		was := isFolded(folds, k)
		if folds[k] = to(was); folds[k] || sel == "" {
			sel = titles[at].key // a file inside goes with the fold
			geoGen++
		}
		refolded()
		// Its title may have been above the view.
		if c := titles[at].y; folds[k] && c < target+fadePt {
			scrollTo(math.Max(0, c-fadePt-itemPitch/2))
			draw(false)
		}
	}
	foldAll := func(folded bool) {
		titles, at, _ := here()
		if l, err := loadList(path); err == nil {
			for _, g := range withExtras(l, allFiles, nil).Groups { // folded or not
				if g.key != "" {
					folds[g.key] = folded
				}
			}
		}
		if folded && len(titles) > 0 {
			for at > 0 && titles[at].group.part {
				at-- // it folds away with the others
			}
			sel = titles[at].key
			geoGen++
		}
		refolded()
	}
	var pending rune // the first of two keys

	// handleKey acts on a key press and reports whether it quits.
	handleKey := func(k keyPress) bool {
		if find.input {
			findKey(k)
			return false
		}
		if edit != nil {
			noteKey(k)
			return false
		}
		if picked {
			picked = false
			switch {
			case waits && k.is('a', 0):
				decide(approve)
			case waits && k.is('r', 0):
				decide(change)
			case !waits && k.is('s', 0):
				decide(remark)
			default:
				draw(false)
			}
			return false
		}
		first := pending // of two keys, such as za
		pending = 0
		switch {
		case first == 'g' && k.is('g', 0):
			toEnd(false)
			return false
		case first == ']' && k.is(']', 0):
			section(1)
			return false
		case first == '[' && k.is('[', 0):
			section(-1)
			return false
		case first == 'z':
			switch {
			case k.is('a', 0):
				foldHere(func(folded bool) bool { return !folded })
			case k.is('o', 0):
				foldHere(func(bool) bool { return false })
			case k.is('c', 0):
				foldHere(func(bool) bool { return true })
			case k.is('R', 0) || k.is('r', modShift):
				foldAll(false)
			case k.is('M', 0) || k.is('m', modShift):
				foldAll(true)
			}
			return false
		}
		if _, ok := openCard(); ok && (k.is('q', 0) || k.is(keyEscape, 0)) {
			peekAt(false)
			return false
		}
		switch {
		case k.is('/', 0) || k.is('f', modCtrl) || k.is('f', modSuper):
			startFind()
		case find.open && k.is('n', 0):
			findStep(1)
		case find.open && (k.is('N', 0) || k.is('n', modShift)):
			findStep(-1)
		case find.open && (k.is(keyEscape, 0) || k.is('c', modCtrl)):
			closeFind()
		case k.is('q', 0) || k.is('c', modCtrl):
			return true
		case !find.open && (k.is('j', 0) || k.is(keyDown, 0)):
			move(1)
		case !find.open && (k.is('k', 0) || k.is(keyUp, 0)):
			move(-1)
		case k.is('d', modCtrl):
			scrollBy(halfDown)
		case k.is('u', modCtrl):
			scrollBy(halfUp)
		case k.is('g', 0), !find.open && (k.is('z', 0) || k.is(']', 0) || k.is('[', 0)):
			pending = k.code
		case !find.open && k.is('c', 0):
			commentSelected()
		case (k.is('S', 0) || k.is('s', modShift)) && reviewing().show:
			picked = said == ""
			draw(false)
		case !find.open && (k.is(keyEnter, 0) || k.is(' ', 0) && strings.HasPrefix(sel, "group ")):
			actSelected()
		case !find.open && strings.HasPrefix(sel, "step ") && (k.is('h', 0) || k.is(keyLeft, 0)):
			aside(-1)
		case !find.open && strings.HasPrefix(sel, "step ") && (k.is('l', 0) || k.is(keyRight, 0)):
			aside(1)
		case k.is(keyEscape, 0) && sel != "":
			sel = ""
			geoGen++
			draw(false)
		case k.is('k', 0) || k.is(keyUp, 0):
			scrollBy(lineUp)
		case k.is('j', 0) || k.is(keyDown, 0):
			scrollBy(lineDown)
		case k.is('b', 0) || k.is('u', 0) || k.is(keyPageUp, 0):
			scrollBy(pageUp)
		case k.is(' ', 0) || k.is('d', 0) || k.is(keyPageDown, 0):
			scrollBy(pageDown)
		case k.is(keyHome, 0):
			toEnd(false)
		case k.is('G', 0) || k.is('g', modShift) || k.is(keyEnd, 0):
			toEnd(true)
		case k.is('f', 0): // follow the active item again
			follow = true
			draw(false)
		case k.is('r', 0) || k.is('l', modCtrl):
			draw(true)
		}
		return false
	}

	draw(true)
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	defer stopAnim()
	// Re-ask for colors often: switching Rex's theme sends no report (2031
	// is for the system's light and dark), so asking is how a new theme
	// shows up. It's a few short queries.
	recolor := time.NewTicker(colorPoll)
	defer recolor.Stop()
	dotsTick := time.NewTicker(dotCycle / dotFrames)
	defer dotsTick.Stop()
	// A theme change answers in a reply for each color; wait a moment after the first so they redraw once, together.
	var repaint <-chan time.Time
	for {
		select {
		case <-tick.C:
			draw(false)
		case now := <-animC:
			step(now)
		case <-recolor.C:
			queryColors(w)
			w.Flush()
		case <-dotsTick.C:
			dance()
			w.Flush()
		case <-repaint:
			repaint = nil
			if p := colors.palette(); p != pal {
				pal = p
				_ = writeState(themePath(), []byte(colors.String()+"\n"))
				draw(true)
			}
		case f := <-filesC:
			allFiles, filesStamp = f, fmt.Sprint(f)
			draw(false)
		case <-leafDone:
			leafOpen = false
		case <-typed:
			typed = nil
			showNote()
			draw(false)
		case n := <-sentC:
			if !n.done {
				said = n.said
				draw(false)
				break
			}
			sending = false
			if n.err != nil {
				say("Not sent: "+n.err.Error(), 10*time.Second)
				break
			}
			rv.Notes = nil
			if n.d != remark {
				rv.Sent = n.version
			}
			_ = saveReview(name, rv)
			rvStamp++
			say(map[decision]string{approve: "Approved: sent to the agent", change: "Sent: the agent will change the plan", remark: "Sent to the agent"}[n.d], 6*time.Second)
		case <-winch:
			draw(true)
		case ev, open := <-events:
			if !open {
				return nil
			}
			switch {
			case ev.scheme:
				queryColors(w)
				w.Flush()
			case ev.osc != "":
				if colors.apply(ev.osc) && repaint == nil && colors.palette() != pal {
					repaint = time.After(colorSettle)
				}
			case ev.mouse != mouseNone || ev.click:
				if ev = pixels.place(ev, lastSize, w); !mouse(ev) && ev.click {
					clicked(ev.col, ev.row)
				}
			case ev.scroll != scrollNone:
				scrollBy(ev.scroll)
			case ev.paste != "":
				if find.input {
					find.edit.paste(ev.paste)
					edited()
				} else if edit != nil {
					edit.field.paste(ev.paste)
					geoGen++
					showNote()
					draw(false)
				}
			case ev.key.code != 0:
				if handleKey(ev.key) {
					return nil
				}
			}
		case <-quit:
			return nil
		}
	}
}
