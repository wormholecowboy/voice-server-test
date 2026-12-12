// Command mkicon draws the app icons (a microphone on a dark square) into
// web/icons/. Run it from the repo root: go run ./tools/mkicon
package main

import (
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
)

var (
	bg = color.RGBA{0x11, 0x18, 0x27, 0xff} // matches the app's dark theme
	fg = color.RGBA{0x34, 0xd3, 0x99, 0xff} // the talk button's green
)

func main() {
	dir := filepath.Join("web", "icons")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatal(err)
	}
	for _, n := range []int{180, 192, 512} {
		if err := write(filepath.Join(dir, "icon-"+strconv.Itoa(n)+".png"), draw(n)); err != nil {
			log.Fatal(err)
		}
	}
}

// draw renders the icon at n x n. Shapes are defined on a 0..1 square and
// sampled 4x4 per pixel for smooth edges.
func draw(n int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	const ss = 4
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			hits := 0
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					u := (float64(x) + (float64(sx)+0.5)/ss) / float64(n)
					v := (float64(y) + (float64(sy)+0.5)/ss) / float64(n)
					if mic(u, v) {
						hits++
					}
				}
			}
			a := float64(hits) / (ss * ss)
			img.Set(x, y, mix(bg, fg, a))
		}
	}
	return img
}

// mic reports whether point (u, v) is on the microphone glyph.
func mic(u, v float64) bool {
	const cx = 0.5
	// Head: a capsule from y 0.20 to 0.56, half width 0.12.
	if capsule(u, v, cx, 0.32, 0.44, 0.12) {
		return true
	}
	// Holder: a U-shaped arc around the lower head.
	r := math.Hypot(u-cx, v-0.44)
	if v >= 0.44 && r > 0.18 && r < 0.225 {
		return true
	}
	if v >= 0.36 && v < 0.44 && math.Abs(math.Abs(u-cx)-0.2025) < 0.0225 {
		return true
	}
	// Stem and base.
	if math.Abs(u-cx) < 0.022 && v > 0.66 && v < 0.78 {
		return true
	}
	return math.Abs(u-cx) < 0.13 && math.Abs(v-0.79) < 0.022
}

// capsule is a vertical stadium between y0 and y1 with radius r.
func capsule(u, v, cx, y0, y1, r float64) bool {
	cy := math.Max(y0, math.Min(y1, v))
	return math.Hypot(u-cx, v-cy) <= r
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	l := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t + 0.5) }
	return color.RGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), 0xff}
}

func write(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
