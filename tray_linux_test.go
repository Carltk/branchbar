//go:build linux

package main

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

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

// The menu's layout is the root (0) with one child per entry, each carrying
// its label; a "clicked" event runs the entry; unknown ids are refused.
func TestTrayMenu(t *testing.T) {
	ran := make(chan string, 2)
	m := &trayMenu{entries: []menuEntry{
		{"Open panel", func() { ran <- "open" }},
		{"Quit BranchBar", func() { ran <- "quit" }},
	}}
	_, l, err := m.GetLayout(0, -1, nil)
	if err != nil || l.ID != 0 || len(l.Children) != 2 {
		t.Fatalf("layout: %+v %v", l, err)
	}
	c, ok := l.Children[1].Value().(menuLayout)
	if !ok || c.ID != 2 || c.Props["label"].Value() != "Quit BranchBar" {
		t.Fatalf("child 2: %#v", l.Children[1].Value())
	}
	if dbus.SignatureOf(l).String() != "(ia{sv}av)" {
		t.Errorf("layout signature %s, want (ia{sv}av)", dbus.SignatureOf(l))
	}
	if err := m.Event(1, "clicked", dbus.MakeVariant(""), 0); err != nil {
		t.Fatal(err)
	}
	if got := <-ran; got != "open" {
		t.Errorf("entry 1 ran %q", got)
	}
	m.Event(2, "hovered", dbus.MakeVariant(""), 0) // not a click: nothing runs
	if _, _, err := m.GetLayout(9, -1, nil); err == nil {
		t.Error("layout of a missing id was not refused")
	}
	props, _ := m.GetGroupProperties(nil, nil)
	if len(props) != 3 {
		t.Errorf("group properties for all: %d entries, want 3", len(props))
	}
	select {
	case got := <-ran:
		t.Errorf("a non-click ran %q", got)
	default:
	}
}
