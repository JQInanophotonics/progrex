package main

import (
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func rgb(r, g, b uint8) color.RGBA { return color.RGBA{r, g, b, 255} }

// themedPalette is a made-up theme with these colors.
func themedPalette(text, bg, blue color.RGBA) palette {
	return theme{text: text, bg: bg, blue: blue, red: rgb(210, 15, 57), green: rgb(64, 160, 43), yellow: rgb(223, 142, 29)}.palette()
}

var lightPalette = themedPalette(rgb(18, 20, 23), rgb(255, 255, 255), rgb(49, 95, 189))

func TestParseRGB(t *testing.T) {
	cases := map[string]color.RGBA{
		"ffff/8080/0000": {255, 128, 0, 255},
		"1818/1b1b/1818": {24, 27, 24, 255},
		"f/8/0":          {255, 136, 0, 255},
	}
	for in, want := range cases {
		if got, ok := parseRGB(in); !ok || got != want {
			t.Errorf("parseRGB(%q) = %v, %v; want %v", in, got, ok, want)
		}
	}
	if _, ok := parseRGB("zz/00/00"); ok {
		t.Error("bad hex accepted")
	}
}

func TestThemeComesFromTheTerminal(t *testing.T) {
	var th theme
	// What Rex says of a pane no app has shown yet.
	for _, r := range []string{"4;1;rgb:cccc/6666/6666", "4;2;rgb:b5b5/bdbd/6868", "4;3;rgb:f0f0/c6c6/7474", "4;4;rgb:8181/a2a2/bebe"} {
		if !th.apply(r) {
			t.Fatalf("apply(%q) = false", r)
		}
	}
	th.apply("10;rgb:c6c6/d0d0/f5f5")
	th.apply("11;rgb:3030/3434/4646")
	if th.known() {
		t.Error("it took the stand-in colors for the theme's")
	}
	for _, r := range []string{"4;1;rgb:e7e7/8282/8484", "4;2;rgb:a6a6/d1d1/8989", "4;3;rgb:e5e5/c8c8/9090", "4;4;rgb:8c8c/aaaa/eeee"} {
		th.apply(r)
	}
	if want := "#c6d0f5 #303446 #e78284 #a6d189 #e5c890 #8caaee"; !th.known() || th.String() != want {
		t.Errorf("theme = %v, want %v", th, want)
	}
	for _, r := range []string{"4;6;rgb:ffff/0000/0000", "4;1;rgb:zz/0/0", "52;c;x"} {
		if was := th; th.apply(r) || th != was {
			t.Errorf("apply(%q) did something", r)
		}
	}
	if got, err := parseTheme(th.String()); err != nil || got != th {
		t.Errorf("parseTheme = %v, %v", got, err)
	}
	for _, bad := range []string{"", "#ffffff", "#c6d0f5 #303446 #e78284 #a6d189 #e5c890 blue!!"} {
		if _, err := parseTheme(bad); err == nil {
			t.Errorf("parseTheme(%q) took it", bad)
		}
	}
	p := th.palette()
	if p.bg != th.bg || p.text != th.text || p.accent != th.blue || p.good() != th.green || p.bad() != th.red || p.ask() != th.yellow {
		t.Errorf("palette = %+v", p)
	}
}

// A new theme in Rex changes every color, and none stays from the last one.
func TestNewThemeChangesEveryColor(t *testing.T) {
	look := func(s string) []color.RGBA {
		th, err := parseTheme(s)
		if err != nil {
			t.Fatal(err)
		}
		p := th.palette()
		return []color.RGBA{p.bg, p.title, p.text, p.doneText, p.divider, p.box, p.accent, p.activeBg, p.check, p.good(), p.bad(), p.ask()}
	}
	a, b := look("#4c4f69 #eff1f5 #d20f39 #40a02b #df8e1d #1e66f5"), look("#202328 #ffffff #c6242c #14661e #995c00 #0b60ed")
	for i := range a {
		if a[i] == b[i] {
			t.Errorf("color %d stayed %v", i, a[i])
		}
	}
}

// The grays sit at the same place between the text and the background in every
// theme: a light one and a dark one that swap the two get mirrored grays.
func TestGraysAreTheSameInEveryTheme(t *testing.T) {
	a, b := rgb(40, 40, 40), rgb(240, 240, 240)
	light, dark := themedPalette(a, b, rgb(0, 0, 200)), themedPalette(b, a, rgb(0, 0, 200))
	for name, pair := range map[string][2]color.RGBA{
		"divider": {light.divider, dark.divider},
		"box":     {light.box, dark.box},
		"done":    {light.doneText, dark.doneText},
	} {
		if d := int(pair[0].R) + int(pair[1].R) - 280; d < -1 || d > 1 {
			t.Errorf("%s = %v in a light theme, %v in a dark one", name, pair[0], pair[1])
		}
	}
}

// No color is written in the code: they all come from the theme.
func TestNoColorOfItsOwn(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fixed := regexp.MustCompile(`color\.(RGBA|NRGBA|Gray)\{\s*(0x)?[0-9a-fA-F]+\s*,|rgb\(\s*(0x)?[0-9]|color\.(White|Black)\b`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if at := fixed.FindString(string(src)); at != "" {
			t.Errorf("%s has a color of its own: %s", f, at)
		}
	}
}
