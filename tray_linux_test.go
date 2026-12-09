//go:build linux

package main

import "testing"

// The chip says repo name and PR part, and is drawn wide enough that GNOME's
// host shows it unscaled (at least 1.5 times as wide as tall).
func TestChipRunsAndRender(t *testing.T) {
	s := &Snapshot{Repo: Repo{Name: "WebFMS"}, PRsLoaded: true, PRs: []PR{{Number: 4}, {Number: 31}}}
	runs := chipRuns(s)
	if len(runs) != 2 || runs[0].Text != "WebFMS" || runs[1].Text != " · 2 PR" {
		t.Fatalf("runs = %+v", runs)
	}
	if got := chipRuns(&Snapshot{})[0].Text; got != "BranchBar" {
		t.Errorf("no repo: name %q, want BranchBar", got)
	}
	img := renderChip(runs, 22)
	b := img.Bounds()
	if b.Dy() != 22 || 2*b.Dx() < 3*b.Dy() {
		t.Fatalf("chip %v: want 22 high and at least 33 wide", b)
	}
	// Something is drawn in the icon area and in the text area.
	ink := func(x0, x1 int) int {
		n := 0
		for y := 0; y < b.Dy(); y++ {
			for x := x0; x < x1; x++ {
				if img.NRGBAAt(x, y).A > 0 {
					n++
				}
			}
		}
		return n
	}
	icon := 22 * 2 / 3
	if ink(0, icon) == 0 {
		t.Error("no branch mark drawn")
	}
	if ink(icon, b.Dx()) < 50 {
		t.Error("no text drawn")
	}
}

func TestHostSafeWidth(t *testing.T) {
	for _, c := range []struct{ w, h, want int }{{10, 22, 22}, {25, 22, 33}, {33, 22, 33}, {90, 22, 90}} {
		if got := hostSafeWidth(c.w, c.h); got != c.want {
			t.Errorf("hostSafeWidth(%d, %d) = %d, want %d", c.w, c.h, got, c.want)
		}
	}
}
