//go:build !windows && !linux

package main

import (
	"log"
	"os"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/op"
	"gioui.org/unit"
)

// runApp on macOS (untested) opens the panel as an ordinary
// window. Linux has its own shell (app_linux.go): a top-panel item that opens
// this window.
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
