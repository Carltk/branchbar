//go:build windows

package main

import (
	"image"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/ncruces/zenity"
	"golang.org/x/sys/windows"
)

// Everything that touches our own window runs on the Gio window thread via
// w.Run. Calling a message-sending user32 function from the event goroutine
// deadlocks: that thread is blocked handing us the current event. The window
// thread is also the only DPI-aware one, so positions are read there too.

var (
	user32             = windows.NewLazySystemDLL("user32.dll")
	pSetWindowPos      = user32.NewProc("SetWindowPos")
	pGetWindowLongW    = user32.NewProc("GetWindowLongW")
	pSetWindowLongW    = user32.NewProc("SetWindowLongW")
	pGetWindowRect     = user32.NewProc("GetWindowRect")
	pMonitorFromWindow = user32.NewProc("MonitorFromWindow")
	pGetMonitorInfoW   = user32.NewProc("GetMonitorInfoW")
	pGetAsyncKeyState  = user32.NewProc("GetAsyncKeyState")
	pGetCursorPos      = user32.NewProc("GetCursorPos")
	pGetForeground     = user32.NewProc("GetForegroundWindow")
	pMonitorFromPoint  = user32.NewProc("MonitorFromPoint")
	pSetWindowLongPtrW = user32.NewProc("SetWindowLongPtrW")
	pCallWindowProcW   = user32.NewProc("CallWindowProcW")
	pShowWindow        = user32.NewProc("ShowWindow")
)

const (
	hwndTopmost    = ^uintptr(0) // (HWND)-1
	swpNoSize      = 0x0001
	swpNoMove      = 0x0002
	swpNoZOrder    = 0x0004
	swpNoActivate  = 0x0010
	swpFrameChange = 0x0020
	monitorNearest = 2
	snapPx         = 24
)

type fitReq struct {
	want image.Point
	open bool
}

type winApp struct {
	w    *app.Window
	m    *Model
	ui   *ui
	hwnd atomic.Uintptr
	req  atomic.Pointer[fitReq]

	// Window thread only.
	wasOpen bool
	chipPos [2]int
}

func runApp(m *Model, startOpen bool) {
	if !firstInstance() {
		log.Print("BranchBar is already running; exiting")
		return
	}
	a := &winApp{m: m}
	a.ui = newUI(m, systemFonts())
	a.ui.showChip = true
	a.ui.fit = a.fit
	a.ui.open.Store(startOpen)
	a.ui.owner = func() []zenity.Option {
		if h := a.hwnd.Load(); h != 0 {
			return []zenity.Option{zenity.Attach(h)}
		}
		return nil
	}
	go func() {
		w := new(app.Window)
		// Not app.TopMost: on Gio v0.10.3 it leaves the window unable to go
		// top-most at all. Set on the handle instead (setTopmost).
		w.Option(app.Title("BranchBar"), app.Decorated(false), app.Size(unit.Dp(150), unit.Dp(chipH)))
		a.w = w
		m.notify = w.Invalidate
		go m.run()
		a.loop()
		os.Exit(0)
	}()
	app.Main()
}

// firstInstance holds a named mutex for the life of the process. A window
// title would match an Explorer window open on a folder of the same name.
func firstInstance() bool {
	name, _ := windows.UTF16PtrFromString(`Local\BranchBar-single-instance`)
	h, err := windows.CreateMutex(nil, false, name)
	if err == windows.ERROR_ALREADY_EXISTS {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return false
	}
	return true // the handle stays open until exit
}

func (a *winApp) loop() {
	var ops op.Ops
	attached, focused := false, false
	trace := os.Getenv("BRANCHBAR_TRACE") != ""
	for {
		ev := a.w.Event()
		if trace {
			log.Printf("event %T", ev)
		}
		switch e := ev.(type) {
		case app.DestroyEvent:
			if e.Err != nil {
				log.Print(e.Err)
			}
			return
		case app.Win32ViewEvent:
			if e.Valid() && !attached {
				attached = true
				go a.attach(e.HWND)
			}
		case app.ConfigEvent:
			// Clicking anywhere else closes the panel, like a menu. Only a
			// real loss counts: the first event reports "not focused" too.
			was := focused
			focused = e.Config.Focused
			if was && !focused && a.ui.open.Load() {
				a.ui.setOpen(false)
				a.w.Invalidate()
			}
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			a.ui.layout(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

func (a *winApp) attach(hwnd uintptr) {
	a.w.Run(func() {
		setToolWindow(hwnd)
		subclassHitTest(hwnd)
		setTopmost(hwnd)
		st := a.m.State()
		x, y := st.X, st.Y
		// First run, or saved on a monitor that is no longer there (undocked,
		// resolution change): the top edge, toward the right of this monitor.
		if !st.HasPos || !onAMonitor(x, y) {
			if wk, ok := monitorWork(hwnd); ok {
				x, y = wk.Max.X-gioPx(hwnd, 560), wk.Min.Y
			}
		}
		moveWindow(hwnd, x, y)
		a.hwnd.Store(hwnd)
		if r := a.req.Load(); r != nil {
			a.apply(*r)
		}
	})
	a.w.Invalidate()
	go a.follow()
	go a.dismiss()
	if os.Getenv("BRANCHBAR_TEST_ADD") != "" { // test hook: open the folder dialog
		go a.ui.addRepo()
	}
}

// dismiss closes the open panel on a press outside it, Esc, or another
// window coming to the front, as a menu does. The window never takes focus
// (WS_EX_NOACTIVATE), so focus loss cannot tell us. A press is the button's
// down edge or its "pressed since last asked" bit, so a tap shorter than the
// poll still counts. Cursor and rect are both read on this thread, so both
// are in the same (possibly DPI-virtualised) coordinates.
func (a *winApp) dismiss() {
	const vkL, vkR, vkEsc = 0x01, 0x02, 0x1B
	key := func(vk uintptr) (down, since bool) {
		r, _, _ := pGetAsyncKeyState.Call(vk)
		return r&0x8000 != 0, r&1 != 0
	}
	was := false
	var front uintptr
	for range time.Tick(20 * time.Millisecond) {
		lDown, lSince := key(vkL)
		rDown, rSince := key(vkR)
		escDown, _ := key(vkEsc)
		now := lDown || rDown
		if !a.ui.open.Load() || a.ui.modal.Load() {
			was, front = now, 0
			continue
		}
		fg, _, _ := pGetForeground.Call()
		if front == 0 {
			// First sample since opening: the "since" bits still hold
			// presses from before the panel was open. Note and skip.
			front, was = fg, now
			continue
		}
		press := (now && !was) || lSince || rSince
		was = now
		switched := fg != front && fg != a.hwnd.Load()
		if !press && !escDown && !switched {
			continue
		}
		if press && !escDown && !switched {
			var pt struct{ X, Y int32 }
			pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			var r struct{ L, T, R, B int32 }
			pGetWindowRect.Call(a.hwnd.Load(), uintptr(unsafe.Pointer(&r)))
			if pt.X >= r.L && pt.X < r.R && pt.Y >= r.T && pt.Y < r.B {
				continue
			}
		}
		a.ui.setOpen(false)
		a.w.Invalidate()
		front = 0
	}
}

// gioPx is a rough dp→px for placing the first window before any frame.
func gioPx(hwnd uintptr, dp int) int {
	dpi, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("GetDpiForWindow").Call(hwnd)
	if dpi == 0 {
		dpi = 96
	}
	return dp * int(dpi) / 96
}

// fit is called from layout, on the event goroutine, so it only records the
// request; the window thread applies the newest one.
func (a *winApp) fit(want image.Point, open bool) {
	a.req.Store(&fitReq{want: want, open: open})
	if a.hwnd.Load() == 0 {
		return // attach applies it
	}
	go a.w.Run(func() {
		if r := a.req.Load(); r != nil {
			a.apply(*r)
		}
	})
}

// apply sizes the window. Opening keeps the chip where it is and grows the
// panel down from it, shifted left if it would run off the work area;
// closing puts the chip back exactly where it was. Window thread only.
func (a *winApp) apply(r fitReq) {
	hwnd := a.hwnd.Load()
	x, y, ok := windowPos(hwnd)
	if !ok {
		return
	}
	// Recorded before any SetWindowPos: that call can re-enter apply
	// through Gio's message handling.
	was := a.wasOpen
	a.wasOpen = r.open
	h := r.want.Y
	if r.open {
		// Keep the panel's bottom on the screen; the list scrolls instead.
		if wk, ok := monitorWork(hwnd); ok && y+h > wk.Max.Y {
			h = max(wk.Max.Y-y, gioPx(hwnd, 200))
		}
	}
	switch {
	case r.open && !was:
		a.chipPos = [2]int{x, y}
		nx := x
		if wk, ok := monitorWork(hwnd); ok {
			if nx+r.want.X > wk.Max.X {
				nx = wk.Max.X - r.want.X
			}
			nx = max(nx, wk.Min.X)
		}
		a.ui.chipX.Store(int32(x - nx))
		setRect(hwnd, nx, y, r.want.X, h)
		a.w.Invalidate()
	case !r.open && was:
		a.ui.chipX.Store(0)
		setRect(hwnd, a.chipPos[0], a.chipPos[1], r.want.X, h)
	default:
		setRect(hwnd, x, y, r.want.X, h)
	}
	setTopmost(hwnd)
}

// follow notices the end of a drag of the closed chip: the position changed,
// then held for a beat. It snaps the chip flush to the top edge when let go
// near it, and remembers the spot.
func (a *winApp) follow() {
	var last [2]int
	moving := false
	for range time.Tick(250 * time.Millisecond) {
		hwnd := a.hwnd.Load()
		if a.ui.open.Load() {
			moving = false
			// Gio can put its caption back while the panel is open too,
			// which draws a title bar over the chip; take it off again.
			a.w.Run(func() {
				if r := a.req.Load(); r != nil && r.open && a.wasOpen && framed(hwnd) {
					a.apply(*r)
				}
			})
			continue
		}
		var x, y int
		var ok bool
		a.w.Run(func() {
			if a.wasOpen {
				return // the close has not been applied yet
			}
			x, y, ok = windowPos(hwnd)
			// Gio can re-apply its own window style after our resize, and
			// the overlapped style's minimum height wins; put it back.
			if r := a.req.Load(); ok && r != nil && !r.open && (framed(hwnd) || windowSize(hwnd) != r.want) {
				a.apply(*r)
			}
		})
		if !ok {
			continue
		}
		if p := [2]int{x, y}; p != last {
			if last != [2]int{} {
				moving = true
			}
			last = p
			continue
		}
		if !moving {
			continue
		}
		moving = false
		a.w.Run(func() {
			x, y, ok = windowPos(hwnd)
			if wk, okw := monitorWork(hwnd); ok && okw && y != wk.Min.Y && y-wk.Min.Y > -snapPx && y-wk.Min.Y < snapPx {
				y = wk.Min.Y
				moveWindow(hwnd, x, y)
			}
		})
		last = [2]int{x, y}
		a.m.SavePos(x, y)
		log.Printf("saved position %d,%d", x, y)
	}
}

// setToolWindow keeps the chip off the taskbar and Alt-Tab, and stops a
// click from activating it: Gio's pointer capture does not survive the
// activation a first click on an unfocused window brings.
func setToolWindow(hwnd uintptr) {
	const (
		gwlExStyle     = ^uintptr(19) // (int)-20
		wsExToolWindow = 0x00000080
		wsExAppWindow  = 0x00040000
		wsExNoActivate = 0x08000000
	)
	ex, _, _ := pGetWindowLongW.Call(hwnd, gwlExStyle)
	want := (uint32(ex) &^ wsExAppWindow) | wsExToolWindow | wsExNoActivate
	if os.Getenv("BRANCHBAR_TEST_ACTIVATE") != "" {
		// Injected input reaches a Gio window only while it is focused, so
		// tests let it take focus; real clicks need no such thing.
		want &^= wsExNoActivate
	}
	// The taskbar reads the style only when a window is shown, and Gio has
	// shown it already with WS_EX_APPWINDOW: hide, restyle, show again, or
	// the button stays.
	const (
		swHide           = 0
		swShowNoActivate = 4
	)
	pShowWindow.Call(hwnd, swHide)
	pSetWindowLongW.Call(hwnd, gwlExStyle, uintptr(want))
	pShowWindow.Call(hwnd, swShowNoActivate)
}

var origWndProc uintptr

// subclassHitTest makes the window's edges part of the client area. Gio
// gives an undecorated window a resize border, and the chip sits flush
// against the top of the screen, where a quick click would land on it:
// a resize cursor and no click. The grip still answers HTCAPTION.
func subclassHitTest(hwnd uintptr) {
	const (
		gwlpWndProc  = ^uintptr(3) // (int)-4
		wmNCHitTest  = 0x0084
		htClient     = 1
		htLeft       = 10
		htBottomRite = 17
	)
	proc := syscall.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
		r, _, _ := pCallWindowProcW.Call(origWndProc, h, msg, wp, lp)
		if msg == wmNCHitTest && r >= htLeft && r <= htBottomRite {
			return htClient
		}
		return r
	})
	origWndProc, _, _ = pSetWindowLongPtrW.Call(hwnd, gwlpWndProc, proc)
}

// onAMonitor reports whether a point lies on any monitor now attached.
func onAMonitor(x, y int) bool {
	const monitorDefaultToNull = 0
	pt := uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32
	m, _, _ := pMonitorFromPoint.Call(pt, monitorDefaultToNull)
	return m != 0
}

func setTopmost(hwnd uintptr) {
	pSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

func windowPos(hwnd uintptr) (x, y int, ok bool) {
	var r struct{ L, T, R, B int32 }
	res, _, _ := pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return int(r.L), int(r.T), res != 0
}

func windowSize(hwnd uintptr) image.Point {
	var r struct{ L, T, R, B int32 }
	pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return image.Pt(int(r.R-r.L), int(r.B-r.T))
}

// monitorWork is the work area of the monitor the window is mostly on, so a
// taskbar along an edge stays uncovered.
func monitorWork(hwnd uintptr) (image.Rectangle, bool) {
	m, _, _ := pMonitorFromWindow.Call(hwnd, monitorNearest)
	if m == 0 {
		return image.Rectangle{}, false
	}
	var mi struct {
		Size      uint32
		Mon, Work struct{ L, T, R, B int32 }
		Flags     uint32
	}
	mi.Size = uint32(unsafe.Sizeof(mi))
	res, _, _ := pGetMonitorInfoW.Call(m, uintptr(unsafe.Pointer(&mi)))
	return image.Rect(int(mi.Work.L), int(mi.Work.T), int(mi.Work.R), int(mi.Work.B)), res != 0
}

func moveWindow(hwnd uintptr, x, y int) {
	pSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
}

// setRect places and sizes the window as a popup. Gio makes every window
// overlapped, and Windows will not let an overlapped window be shorter than
// SM_CYMIN however small WM_GETMINMAXINFO says it may be; a popup has no
// such floor. (Learned in SessionLights.)
const (
	gwlStyle        = ^uintptr(15) // (int)-16
	wsPopup         = 0x80000000
	wsOverlappedWin = 0x00CF0000
)

// framed reports whether the window has any part of the overlapped style
// (caption, frame) back.
func framed(hwnd uintptr) bool {
	st, _, _ := pGetWindowLongW.Call(hwnd, gwlStyle)
	return uint32(st)&wsOverlappedWin != 0
}

func setRect(hwnd uintptr, x, y, w, h int) {
	st, _, _ := pGetWindowLongW.Call(hwnd, gwlStyle)
	if want := (uint32(st) &^ wsOverlappedWin) | wsPopup; want != uint32(st) {
		pSetWindowLongW.Call(hwnd, gwlStyle, uintptr(want))
	}
	pSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), swpNoZOrder|swpNoActivate|swpFrameChange)
}

// systemFonts loads Segoe UI so the chip matches Windows, with Gio's Go
// fonts behind it for any glyph Segoe lacks.
func systemFonts() []font.FontFace {
	dir := filepath.Join(os.Getenv("WINDIR"), "Fonts")
	var faces []font.FontFace
	for _, f := range []struct {
		file string
		w    font.Weight
	}{{"segoeui.ttf", font.Normal}, {"seguisb.ttf", font.SemiBold}} {
		b, err := os.ReadFile(filepath.Join(dir, f.file))
		if err != nil {
			continue
		}
		face, err := opentype.Parse(b)
		if err != nil {
			continue
		}
		faces = append(faces, font.FontFace{Font: font.Font{Typeface: "Segoe UI", Weight: f.w}, Face: face})
	}
	return append(faces, gofont.Collection()...)
}
