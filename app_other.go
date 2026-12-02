//go:build !windows

package main

import (
	"log"
	"os"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/op"
	"gioui.org/unit"
)

// runApp on Linux (and, untested, macOS) opens the panel as an ordinary
// window. Wayland allows no floating top-most chip; the top-panel item that
// opens this window is the next slice (ISA ISC-16).
func runApp(m *Model, _ bool) {
	u := newUI(m, gofont.Collection())
	u.open.Store(true)
	go func() {
		w := new(app.Window)
		w.Option(app.Title("BranchBar"), app.Size(unit.Dp(panelW), unit.Dp(panelH)))
		m.notify = w.Invalidate
		go m.run()
		var ops op.Ops
		for {
			switch e := w.Event().(type) {
			case app.DestroyEvent:
				if e.Err != nil {
					log.Print(e.Err)
				}
				os.Exit(0)
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
				u.layout(gtx)
				e.Frame(gtx.Ops)
			}
		}
	}()
	app.Main()
}
