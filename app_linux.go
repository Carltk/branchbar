//go:build linux

package main

// Linux: Wayland allows no floating top-most chip, so the chip is an item in
// the top panel (tray_linux.go) and the panel is an ordinary window it opens
// and closes. The process lives in the panel item; closing the window keeps
// it. With no tray host on the bus (no AppIndicator extension), the window
// opens at once and closing it quits, as before.

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"sync"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/godbus/dbus/v5"
)

const (
	busName   = "io.github.carltk.BranchBar"
	chipPath  = dbus.ObjectPath("/BranchBar/chip")
	menuPath  = dbus.ObjectPath("/BranchBar/menu")
	ctlIface  = "io.github.carltk.BranchBar"
	chipHPx   = 22 // the panel is usually 32 px; SessionLights draws at 22
	panelName = "BranchBar"
)

type linuxApp struct {
	m *Model
	u *ui

	conn    *dbus.Conn
	item    *trayItem
	iconDir string

	mu    sync.Mutex
	win   *app.Window // nil while the panel is closed
	tray  bool        // a tray host took the chip; without one, closing the panel quits
	drawn string      // what the chip shows now, so an unchanged one is not redrawn
	file  string      // the chip PNG the host has now
	prev  string      // the one before, kept a round so the host never loads a deleted file
}

// ctl is the single-instance hand-off: a second launch asks the first to
// open its panel instead of starting a second chip.
type ctl struct{ a *linuxApp }

func (c ctl) Open() *dbus.Error {
	go c.a.openPanel()
	return nil
}

func runApp(m *Model, startOpen bool) {
	a := &linuxApp{m: m, u: newUI(m, gofont.Collection())}
	a.u.escCloses = true
	m.notify = a.changed
	if err := a.startTray(); err != nil {
		log.Printf("top-panel item: %v; opening the panel as a window", err)
		startOpen = true
	}
	go m.run()
	if startOpen {
		a.openPanel()
	}
	app.Main()
}

// startTray claims the bus name, exports the chip and its menu and registers
// with the watcher. Another BranchBar holding the name is asked to open its
// panel, and this one exits.
func (a *linuxApp) startTray() error {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		log.Print("BranchBar is already running; asking it to open its panel")
		if err := conn.Object(busName, chipPath).Call(ctlIface+".Open", 0).Err; err != nil {
			log.Printf("open the running panel: %v", err)
		}
		os.Exit(0)
	}
	a.conn = conn

	// Chip pictures live in the runtime dir: tmpfs, private to this user,
	// and where GNOME's host treats files as user-writable (no caching).
	rt := os.Getenv("XDG_RUNTIME_DIR")
	if rt == "" {
		rt = os.TempDir()
	}
	a.iconDir = filepath.Join(rt, "branchbar")
	if err := os.MkdirAll(a.iconDir, 0o700); err != nil {
		return err
	}
	if old, _ := filepath.Glob(filepath.Join(a.iconDir, "*.png")); len(old) > 0 {
		for _, f := range old {
			os.Remove(f)
		}
	}

	if err := conn.Export(ctl{a}, chipPath, ctlIface); err != nil {
		return err
	}
	menu := &trayMenu{entries: []menuEntry{
		{"Open panel", a.openPanel},
		{"Quit BranchBar", func() { os.Exit(0) }},
	}}
	if err := exportMenu(conn, menuPath, menu); err != nil {
		return err
	}
	item, err := newTrayItem(conn, chipPath, menuPath, "branchbar", a.toggle)
	if err != nil {
		return err
	}
	a.item = item
	a.drawChip()
	if err := watchWatcher(conn, a.register); err != nil {
		log.Printf("a restarted tray host will not be followed: %v", err)
	}
	if err := item.register(); err != nil {
		return fmt.Errorf("no tray host (%v)", err)
	}
	a.mu.Lock()
	a.tray = true
	a.mu.Unlock()
	log.Printf("top-panel item registered as %s%s", conn.Names()[0], chipPath)
	return nil
}

// register runs when a tray host comes (back): announce the chip again.
func (a *linuxApp) register() {
	if err := a.item.register(); err != nil {
		log.Printf("re-register: %v", err)
		return
	}
	a.mu.Lock()
	a.tray = true
	a.mu.Unlock()
}

// changed is the model's notify: redraw the chip, and the panel if open.
func (a *linuxApp) changed() {
	a.drawChip()
	a.mu.Lock()
	w := a.win
	a.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

// drawChip renders the chip when what it says changed and points the item at
// it. The file name carries a hash of the pixels: the host caches by name.
func (a *linuxApp) drawChip() {
	if a.item == nil {
		return
	}
	s := a.m.Snapshot()
	if s == nil {
		s = &Snapshot{}
	}
	runs := chipRuns(s)
	key := fmt.Sprint(runs)
	a.mu.Lock()
	defer a.mu.Unlock()
	if key == a.drawn {
		return
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, renderChip(runs, chipHPx)); err != nil {
		return
	}
	sum := sha256.Sum256(buf.Bytes())
	path := filepath.Join(a.iconDir, fmt.Sprintf("chip-%x.png", sum[:6]))
	if path != a.file {
		if err := os.WriteFile(path+".tmp", buf.Bytes(), 0o644); err != nil || os.Rename(path+".tmp", path) != nil {
			return
		}
		if a.prev != "" && a.prev != path {
			os.Remove(a.prev)
		}
		a.prev, a.file = a.file, path
		a.item.SetIconFile(path)
	}
	title := panelName + ": " + runs[0].Text + runs[1].Text
	if s.GitErr != "" {
		title += " (" + s.GitErr + ")"
	}
	a.item.SetTitle(title)
	a.drawn = key
}

// toggle is a left click on the chip: open the panel, or close it if open.
func (a *linuxApp) toggle() {
	// Forget the window as soon as its close is asked for: Gio can take a
	// second or two to deliver the DestroyEvent, and an open in that gap
	// must get a new window, not be dropped.
	a.mu.Lock()
	w := a.win
	a.win = nil
	a.mu.Unlock()
	if w != nil {
		log.Print("chip clicked: closing the panel")
		w.Perform(system.ActionClose)
		return
	}
	log.Print("chip clicked: opening the panel")
	a.openPanel()
}

// openPanel opens the panel window, or does nothing if it is open. GNOME
// places it (Wayland lets no client position its own window).
func (a *linuxApp) openPanel() {
	a.mu.Lock()
	if a.win != nil {
		a.mu.Unlock()
		return
	}
	w := new(app.Window)
	a.win = w
	a.mu.Unlock()
	a.u.setOpen(true)
	log.Print("panel opened")
	go a.loop(w)
}

func (a *linuxApp) loop(w *app.Window) {
	w.Option(app.Title(panelName), app.Size(unit.Dp(panelW), unit.Dp(panelH)))
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			if e.Err != nil {
				log.Print(e.Err)
			}
			a.mu.Lock()
			if a.win == w {
				a.win = nil
			}
			newer := a.win != nil // opened again while this one was closing
			tray := a.tray
			a.mu.Unlock()
			log.Print("panel closed")
			if newer {
				return
			}
			a.u.open.Store(false)
			if !tray {
				os.Exit(0)
			}
			return
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			a.u.layout(gtx)
			e.Frame(gtx.Ops)
			if !a.u.open.Load() { // Esc
				a.mu.Lock()
				if a.win == w {
					a.win = nil
				}
				a.mu.Unlock()
				w.Perform(system.ActionClose)
			}
		}
	}
}
