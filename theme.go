package main

import (
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// theme is the terminal theme's own colors. Everything in the pane is one of
// them or a mix of two: progrex has no colors of its own.
type theme struct {
	text, bg                 color.RGBA
	red, green, yellow, blue color.RGBA
}

// slots are the theme's colors as a terminal numbers them (OSC 10, 11 and 4),
// in the order they're asked for.
func (t *theme) slots() []struct {
	osc string
	at  *color.RGBA
} {
	return []struct {
		osc string
		at  *color.RGBA
	}{{"10", &t.text}, {"11", &t.bg}, {"4;1", &t.red}, {"4;2", &t.green}, {"4;3", &t.yellow}, {"4;4", &t.blue}}
}

// known says whether the terminal told all of them.
func (t theme) known() bool {
	for _, s := range t.slots() {
		if s.at.A == 0 {
			return false
		}
	}
	return true
}

// apply records a terminal's reply to a color query and reports whether it
// was one.
func (t *theme) apply(reply string) bool {
	osc, spec, ok := strings.Cut(reply, ";rgb:")
	if !ok {
		return false
	}
	c, ok := parseRGB(spec)
	if !ok {
		return false
	}
	for _, s := range t.slots() {
		if s.osc != osc {
			continue
		}
		if osc == "11" && t.bg.A == 0 {
			// Until an app shows the pane, Rex tells stand-in colors, and no
			// background. The theme's follow this one.
			*t = theme{text: t.text}
		}
		*s.at = c
		return true
	}
	return false
}

// parseRGB reads an X11 color spec like "ffff/8080/0000" (1 to 4 hex digits each).
func parseRGB(spec string) (color.RGBA, bool) {
	parts := strings.Split(spec, "/")
	if len(parts) != 3 {
		return color.RGBA{}, false
	}
	var out [3]uint8
	for i, p := range parts {
		v, err := strconv.ParseUint(p, 16, 32)
		if err != nil || len(p) == 0 || len(p) > 4 {
			return color.RGBA{}, false
		}
		max := float64(uint64(1)<<(4*len(p)) - 1)
		out[i] = uint8(float64(v)/max*255 + 0.5)
	}
	return color.RGBA{out[0], out[1], out[2], 255}, true
}

// String is the theme as --colors takes it: text, background, red, green,
// yellow, blue.
func (t theme) String() string {
	var out []string
	for _, s := range t.slots() {
		out = append(out, fmt.Sprintf("#%02x%02x%02x", s.at.R, s.at.G, s.at.B))
	}
	return strings.Join(out, " ")
}

func parseTheme(s string) (t theme, err error) {
	words := strings.Fields(s)
	slots := t.slots()
	if len(words) != len(slots) {
		return t, errors.New("colors are six: text, background, red, green, yellow, blue, each like #1e66f5")
	}
	for i, w := range words {
		h := strings.TrimPrefix(w, "#")
		c, ok := color.RGBA{}, len(h) == 6
		if ok {
			c, ok = parseRGB(h[:2] + "/" + h[2:4] + "/" + h[4:])
		}
		if !ok {
			return t, fmt.Errorf("not a color: %q", w)
		}
		*slots[i].at = c
	}
	return t, nil
}

// The pane leaves the theme it was last drawn in here, for render, which has
// no terminal to ask.
func themePath() string { return filepath.Join(stateDir(), "theme.colors") }

func lastTheme() (theme, error) {
	data, err := os.ReadFile(themePath())
	if err != nil {
		return theme{}, errors.New("no theme to draw in yet: open the pane once (progrex show), or give --colors \"TEXT BACKGROUND RED GREEN YELLOW BLUE\"")
	}
	return parseTheme(string(data))
}

// palette is what each thing is drawn in: a color of the theme, or a mix of
// its text and background.
func (t theme) palette() palette {
	check := t.bg // on the blue: whichever is easier to read
	if contrast(t.text, t.blue) > contrast(t.bg, t.blue) {
		check = t.text
	}
	return palette{
		bg:       t.bg,
		title:    t.text,
		text:     t.text,
		doneText: mix(t.text, t.bg, 0.48),
		divider:  mix(t.text, t.bg, 0.84),
		box:      mix(t.text, t.bg, 0.62),
		accent:   t.blue,
		activeBg: mix(t.blue, t.bg, 0.84),
		check:    check,
		green:    t.green,
		red:      t.red,
		yellow:   t.yellow,
	}
}
