package main

import (
	_ "embed"
	"fmt"
	"os"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// The design uses SF Pro Text. macOS ships it as a variable font that
// x/image can't instance, so prefer the static OTFs from Apple's SF Pro
// download (developer.apple.com/fonts), then other sans fonts, then Go's
// bundled fonts so the viewer always draws something.
var (
	regularCandidates = []string{
		"/Library/Fonts/SF-Pro-Text-Regular.otf",
		os.ExpandEnv("$HOME/Library/Fonts/SF-Pro-Text-Regular.otf"),
		"/usr/share/fonts/TTF/Inter-Regular.ttf",
		"/usr/share/fonts/truetype/inter/Inter-Regular.ttf",
		"/usr/share/fonts/inter/Inter-Regular.otf",
	}
	boldCandidates = []string{
		"/Library/Fonts/SF-Pro-Text-Bold.otf",
		os.ExpandEnv("$HOME/Library/Fonts/SF-Pro-Text-Bold.otf"),
		"/usr/share/fonts/TTF/Inter-Bold.ttf",
		"/usr/share/fonts/truetype/inter/Inter-Bold.ttf",
		"/usr/share/fonts/inter/Inter-Bold.otf",
	}
)

// Inter (SIL Open Font License), so it looks right with no fonts installed.
var (
	//go:embed fonts/Inter-Regular.ttf
	interRegular []byte
	//go:embed fonts/Inter-SemiBold.ttf
	interSemiBold []byte
	// JetBrains Mono (SIL Open Font License), for code in a plan.
	//go:embed fonts/JetBrainsMono-Regular.ttf
	jetBrainsMono []byte
)

type fontSet struct {
	regular, bold *opentype.Font
	mono          *opentype.Font
	mu            sync.Mutex
	faces         map[faceKey]font.Face
}

type faceKey struct {
	w    weight
	size float64
}

func loadFont(env string, candidates []string, fallback []byte) (*opentype.Font, error) {
	if p := os.Getenv(env); p != "" {
		candidates = append([]string{p}, candidates...)
	}
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if f, err := opentype.Parse(data); err == nil {
			return f, nil
		}
	}
	return opentype.Parse(fallback)
}

func loadFonts() (*fontSet, error) {
	regular, err := loadFont("PROGREX_FONT", regularCandidates, interRegular)
	if err != nil {
		return nil, fmt.Errorf("load regular font: %w", err)
	}
	bold, err := loadFont("PROGREX_FONT_BOLD", boldCandidates, interSemiBold)
	if err != nil {
		return nil, fmt.Errorf("load bold font: %w", err)
	}
	mono, err := opentype.Parse(jetBrainsMono)
	if err != nil {
		return nil, err
	}
	return &fontSet{regular: regular, bold: bold, mono: mono, faces: map[faceKey]font.Face{}}, nil
}

// face returns a face at size device pixels.
func (fs *fontSet) face(bold bool, size float64) font.Face {
	if bold {
		return fs.weighted(weightBold, size)
	}
	return fs.weighted(weightRegular, size)
}

func (fs *fontSet) weighted(w weight, size float64) font.Face {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	k := faceKey{w, size}
	if f, ok := fs.faces[k]; ok {
		return f
	}
	src := fs.regular
	switch w {
	case weightBold:
		src = fs.bold
	case weightMono:
		src = fs.mono
	}
	f, err := opentype.NewFace(src, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	fs.faces[k] = f
	return f
}
