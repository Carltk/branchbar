//go:build linux

package main

// The top-panel chip is a picture: a tray item shows a bitmap, not widgets.
// It reads like the Windows chip: a branch mark, the repo name, the PR count
// coloured by the worst CI result. Transparent, so the panel shows through.

import (
	"image"
	"image/color"
	"math"
	"os"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomedium"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// fontFiles are tried in order, so the chip reads like the rest of the top
// bar; Go's own font if none is there.
var fontFiles = []string{
	"/usr/share/fonts/truetype/ubuntu/UbuntuSans[wdth,wght].ttf",
	"/usr/share/fonts/truetype/noto/NotoSans-Medium.ttf",
	"/usr/share/fonts/truetype/noto/NotoSans-Regular.ttf",
}

var (
	fontOnce sync.Once
	uiFont   *sfnt.Font
	faceMu   sync.Mutex
	faces    = map[int]font.Face{}
)

func loadFont() *sfnt.Font {
	fontOnce.Do(func() {
		for _, p := range fontFiles {
			if b, err := os.ReadFile(p); err == nil {
				if f, err := opentype.Parse(b); err == nil {
					uiFont = f
					return
				}
			}
		}
		uiFont, _ = opentype.Parse(gomedium.TTF)
	})
	return uiFont
}

func faceFor(h int) font.Face {
	faceMu.Lock()
	defer faceMu.Unlock()
	if f, ok := faces[h]; ok {
		return f
	}
	f, err := opentype.NewFace(loadFont(), &opentype.FaceOptions{
		Size: float64(h) * 0.66, DPI: 72, Hinting: font.HintingFull,
	})
	if err != nil {
		return nil
	}
	faces[h] = f
	return f
}

// chipRun is a stretch of chip text in one colour.
type chipRun struct {
	Text string
	Col  color.NRGBA
}

// chipRuns is what the chip says for s: name, then the PR part.
func chipRuns(s *Snapshot) []chipRun {
	pr, c := prSummary(s)
	return []chipRun{{chipName(s), colText}, {" " + pr, c}}
}

// renderChip draws the chip h pixels tall: branch mark, gap, text.
func renderChip(runs []chipRun, h int) *image.NRGBA {
	face := faceFor(h)
	icon := h * 2 / 3
	gap := h / 4
	w := icon + gap
	if face != nil {
		for _, r := range runs {
			w += font.MeasureString(face, r.Text).Ceil()
		}
	}
	w = hostSafeWidth(w, h)
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	drawBranch(img, 0, (h-icon)/2, icon, colAccent)
	if face == nil {
		return img
	}
	m := face.Metrics()
	base := (h + m.Ascent.Ceil() - m.Descent.Ceil()) / 2
	x := icon + gap
	for _, r := range runs {
		d := &font.Drawer{Dst: img, Src: image.NewUniform(r.Col), Face: face, Dot: fixed.P(x, base)}
		d.DrawString(r.Text)
		x = d.Dot.X.Ceil()
	}
	return img
}

// hostSafeWidth is the width GNOME's AppIndicator host draws unscaled: it
// squashes anything less than 1.5 times as wide as tall into a square.
func hostSafeWidth(w, h int) int {
	switch {
	case w <= h:
		return h
	case 2*w < 3*h:
		return (3*h + 1) / 2
	}
	return w
}

// drawBranch is branchIcon's mark (a trunk, a branch curving off it, three
// dots) in an sz-pixel square at (x0, y0), anti-aliased by distance.
func drawBranch(img *image.NRGBA, x0, y0, sz int, c color.NRGBA) {
	k := float64(sz) / 14
	pt := func(x, y float64) [2]float64 { return [2]float64{float64(x0) + x*k, float64(y0) + y*k} }
	var segs [][2][2]float64
	segs = append(segs, [2][2]float64{pt(4, 2), pt(4, 12)})
	// The cubic (4,10) (4,7) (10,7) (10,4), as a polyline.
	prev := pt(4, 10)
	for i := 1; i <= 12; i++ {
		t := float64(i) / 12
		u := 1 - t
		x := u*u*u*4 + 3*u*u*t*4 + 3*u*t*t*10 + t*t*t*10
		y := u*u*u*10 + 3*u*u*t*7 + 3*u*t*t*7 + t*t*t*4
		p := pt(x, y)
		segs = append(segs, [2][2]float64{prev, p})
		prev = p
	}
	dots := [][2]float64{pt(4, 2), pt(4, 12), pt(10, 3)}
	half := 0.8 * k // half the stroke width
	r := 2 * k
	b := img.Bounds()
	for py := max(y0-1, b.Min.Y); py < min(y0+sz+1, b.Max.Y); py++ {
		for px := max(x0-1, b.Min.X); px < min(x0+sz+1, b.Max.X); px++ {
			p := [2]float64{float64(px) + 0.5, float64(py) + 0.5}
			d := math.Inf(1)
			for _, s := range segs {
				d = math.Min(d, segDist(p, s[0], s[1])-half)
			}
			for _, o := range dots {
				d = math.Min(d, math.Hypot(p[0]-o[0], p[1]-o[1])-r)
			}
			cov := math.Max(0, math.Min(1, 0.5-d))
			if cov == 0 {
				continue
			}
			a := uint8(math.Round(float64(c.A) * cov))
			if old := img.NRGBAAt(px, py); old.A >= a {
				continue
			}
			img.SetNRGBA(px, py, color.NRGBA{c.R, c.G, c.B, a})
		}
	}
}

// segDist is the distance from p to the segment a–b.
func segDist(p, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	l2 := dx*dx + dy*dy
	t := 0.0
	if l2 > 0 {
		t = math.Max(0, math.Min(1, ((p[0]-a[0])*dx+(p[1]-a[1])*dy)/l2))
	}
	return math.Hypot(p[0]-(a[0]+t*dx), p[1]-(a[1]+t*dy))
}
