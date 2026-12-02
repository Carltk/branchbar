package main

import (
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Sizes in dp.
const (
	chipH    = 26
	panelW   = 780
	panelH   = 640
	rowH     = 22
	laneW    = 12
	maxLanes = 18
	maxChips = 5
)

func rgb(v uint32) color.NRGBA {
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
}

func alpha(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

var (
	colBg     = rgb(0x1b1c21)
	colChip   = rgb(0x24252c)
	colEdge   = rgb(0x3a3c46)
	colText   = rgb(0xe3e5ea)
	colDim    = rgb(0x8b909b)
	colFaint  = rgb(0x5d616b)
	colHover  = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x10}
	colAccent = rgb(0x4ea1ff)
	colGood   = rgb(0x4cc47a)
	colWarn   = rgb(0xf2a541)
	colBad    = rgb(0xef5b5b)
	colTag    = rgb(0xe8c15a)
	colTree   = rgb(0x2dd4bf)

	lanePalette = []color.NRGBA{
		rgb(0x4ea1ff), rgb(0xf2a541), rgb(0x4cc47a), rgb(0xe0607e),
		rgb(0xa78bfa), rgb(0x2dd4bf), rgb(0xf87171), rgb(0xfacc15),
		rgb(0x60a5fa), rgb(0xfb923c), rgb(0x34d399), rgb(0xf472b6),
	}
)

func laneColor(i int) color.NRGBA { return lanePalette[i%len(lanePalette)] }

func ciColor(c CI) color.NRGBA {
	switch c {
	case CIPass:
		return colGood
	case CIPending:
		return colWarn
	case CIFail:
		return colBad
	}
	return colDim
}

type ui struct {
	m  *Model
	th *material.Theme

	showChip bool                              // false on Linux: the top-panel item is the chip
	open     atomic.Bool                       // the panel is showing
	chipX    atomic.Int32                      // px from the window's left edge to the chip
	fit      func(want image.Point, open bool) // resize the native window; nil leaves it to the OS
	quit     func()                            // right-click on the chip

	chipBtn widget.Clickable
	tabs    []widget.Clickable
	cfgBtn  widget.Clickable
	list    layout.List
	rowBtn  map[string]*widget.Clickable
	prBtn   map[string]*widget.Clickable
	toast   string
	toastAt time.Time

	lastWant image.Point
	lastOpen bool
}

func newUI(m *Model, faces []font.FontFace) *ui {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces))
	th.Palette.Fg = colText
	th.Palette.Bg = colBg
	th.Palette.ContrastBg = colAccent
	return &ui{
		m: m, th: th,
		tabs:   make([]widget.Clickable, len(m.Repos())),
		list:   layout.List{Axis: layout.Vertical},
		rowBtn: map[string]*widget.Clickable{},
		prBtn:  map[string]*widget.Clickable{},
		quit:   func() { os.Exit(0) },
	}
}

func (u *ui) setOpen(v bool) {
	if u.open.Swap(v) != v && v {
		u.m.Poll()
	}
}

func (u *ui) layout(gtx layout.Context) {
	s := u.m.Snapshot()
	u.handleKeys(gtx)
	paint.Fill(gtx.Ops, colBg)

	open := u.open.Load()
	var chip image.Point
	if u.showChip {
		x := int(u.chipX.Load())
		if !open {
			x = 0
		}
		off := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		cgtx := gtx
		cgtx.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(400), gtx.Dp(chipH))}
		chip = u.chip(cgtx, s).Size
		off.Pop()
		chip.X += x
	}

	if open {
		top := 0
		if u.showChip {
			top = gtx.Dp(chipH)
		}
		pgtx := gtx
		if u.fit != nil {
			pgtx.Constraints = layout.Exact(image.Pt(max(gtx.Dp(panelW), chip.X), gtx.Dp(panelH)))
		} else {
			pgtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Max.Y-top))
		}
		off := op.Offset(image.Pt(0, top)).Push(gtx.Ops)
		u.panel(pgtx, s)
		off.Pop()
		edge := clip.Stroke{Path: clip.Rect{Max: gtx.Constraints.Max}.Path(), Width: 1}.Op()
		paint.FillShape(gtx.Ops, colEdge, edge)
		// Ages and the copy note go stale; redraw now and then while open.
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(30 * time.Second)})
	}

	if u.fit != nil {
		want := chip
		if open {
			want = image.Pt(max(gtx.Dp(panelW), chip.X), gtx.Dp(chipH)+gtx.Dp(panelH))
		}
		if want != u.lastWant || open != u.lastOpen {
			u.lastWant, u.lastOpen = want, open
			u.fit(want, open)
		}
	}
}

func (u *ui) handleKeys(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press && u.showChip {
			u.setOpen(false)
			gtx.Execute(op.InvalidateCmd{})
		}
	}
}

// ---- chip ------------------------------------------------------------------

func (u *ui) chip(gtx layout.Context, s *Snapshot) layout.Dimensions {
	for u.chipBtn.Clicked(gtx) {
		log.Printf("chip clicked, open=%v", !u.open.Load())
		u.setOpen(!u.open.Load())
		gtx.Execute(op.InvalidateCmd{})
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &u.quit, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
			go u.quit()
		}
	}

	m := op.Record(gtx.Ops)
	dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(u.grip),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return u.chipBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return branchIcon(gtx, colAccent) }),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							name := s.Repo.Name
							if name == "" {
								name = "BranchBar"
							}
							return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, u.text(name, 12, colText, true))
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, u.prCount(s))
						}),
					)
				})
			})
		}),
	)
	call := m.Stop()

	size := image.Pt(dims.Size.X, gtx.Dp(chipH))
	rr := gtx.Dp(5)
	paint.FillShape(gtx.Ops, colChip, clip.UniformRRect(image.Rectangle{Max: size}, rr).Op(gtx.Ops))
	off := op.Offset(image.Pt(0, (size.Y-dims.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	// On top of the chip, but passing presses through, so a right-click
	// anywhere on it quits while a left-click still reaches the button.
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, &u.quit)
	pass.Pop()
	area.Pop()
	return layout.Dimensions{Size: size}
}

// prCount is "· 3 PR" in the colour of the worst CI state among them.
func (u *ui) prCount(s *Snapshot) layout.Widget {
	switch {
	case s.PRErr != "":
		return u.text("· PR ?", 12, colFaint, false)
	case !s.PRsLoaded:
		return u.text("· …", 12, colFaint, false)
	}
	worst := CINone
	for _, p := range s.PRs {
		worst = max(worst, p.CI())
	}
	c := colDim
	if len(s.PRs) > 0 && worst != CINone {
		c = ciColor(worst)
	}
	return u.text(fmt.Sprintf("· %d PR", len(s.PRs)), 12, c, false)
}

// grip is the drag handle, and the only move area: a chip-wide one would
// swallow the click. It does not move the window while the panel is open.
func (u *ui) grip(gtx layout.Context) layout.Dimensions {
	size := image.Pt(gtx.Dp(14), gtx.Dp(chipH))
	r := gtx.Dp(1.5)
	top := (size.Y - 3*gtx.Dp(5)) / 2
	for row := 0; row < 4; row++ {
		for col := 0; col < 2; col++ {
			c := image.Pt(gtx.Dp(5)+col*gtx.Dp(5), top+row*gtx.Dp(5))
			paint.FillShape(gtx.Ops, colFaint, clip.Ellipse{Min: c.Sub(image.Pt(r, r)), Max: c.Add(image.Pt(r, r))}.Op(gtx.Ops))
		}
	}
	if !u.open.Load() {
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
		pointer.CursorGrab.Add(gtx.Ops)
		area.Pop()
	}
	return layout.Dimensions{Size: size}
}

// branchIcon is a small fork: a trunk with a branch leaving it.
func branchIcon(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	sz := gtx.Dp(14)
	f := func(v float32) float32 { return v * float32(sz) / 14 }
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(f(4), f(2)))
	p.LineTo(f32.Pt(f(4), f(12)))
	p.MoveTo(f32.Pt(f(4), f(10)))
	p.CubeTo(f32.Pt(f(4), f(7)), f32.Pt(f(10), f(7)), f32.Pt(f(10), f(4)))
	paint.FillShape(gtx.Ops, c, clip.Stroke{Path: p.End(), Width: f(1.6)}.Op())
	for _, pt := range []image.Point{{4, 2}, {4, 12}, {10, 3}} {
		r := int(f(2))
		ctr := image.Pt(int(f(float32(pt.X))), int(f(float32(pt.Y))))
		paint.FillShape(gtx.Ops, c, clip.Ellipse{Min: ctr.Sub(image.Pt(r, r)), Max: ctr.Add(image.Pt(r, r))}.Op(gtx.Ops))
	}
	return layout.Dimensions{Size: image.Pt(sz, sz)}
}

// ---- panel -----------------------------------------------------------------

type itemKind int

const (
	itemHeader itemKind = iota
	itemNote
	itemPR
	itemTree
	itemCommit
)

type item struct {
	kind  itemKind
	text  string
	color color.NRGBA
	pr    PR
	tree  Worktree
	row   int
}

func (u *ui) items(s *Snapshot) []item {
	var it []item
	if len(u.m.Repos()) == 0 {
		return []item{{kind: itemNote, text: "No repos yet. Add them to " + configPath() + " and restart.", color: colWarn}}
	}
	prHead := fmt.Sprintf("Open PRs  %d", len(s.PRs))
	switch {
	case s.PRErr != "":
		prHead = "Open PRs  —  " + s.PRErr
	case !s.PRsLoaded:
		prHead = "Open PRs  —  loading"
	}
	it = append(it, item{kind: itemHeader, text: prHead})
	for _, p := range s.PRs {
		it = append(it, item{kind: itemPR, pr: p})
	}
	if len(s.Worktrees) > 1 {
		it = append(it, item{kind: itemHeader, text: fmt.Sprintf("Worktrees  %d", len(s.Worktrees))})
		for _, w := range s.Worktrees {
			it = append(it, item{kind: itemTree, tree: w})
		}
	}
	head := "History"
	if s.GitErr != "" {
		head = "History  —  " + s.GitErr
	}
	it = append(it, item{kind: itemHeader, text: head})
	for i := range s.Rows {
		it = append(it, item{kind: itemCommit, row: i})
	}
	return it
}

func (u *ui) panel(gtx layout.Context, s *Snapshot) layout.Dimensions {
	items := u.items(s)
	byBranch := prsByBranch(s.PRs)
	trees := worktreesAt(s.Worktrees)
	lanes := u.visibleLanes(s, items)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.header(gtx, s) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(gtx.Constraints.Max.X, 1)
			paint.FillShape(gtx.Ops, colEdge, clip.Rect{Max: sz}.Op())
			return layout.Dimensions{Size: sz}
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return u.list.Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
				it := items[i]
				switch it.kind {
				case itemHeader:
					return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(3), Left: unit.Dp(10)}.Layout(gtx, u.text(it.text, 11, colDim, true))
				case itemNote:
					return layout.UniformInset(unit.Dp(12)).Layout(gtx, u.text(it.text, 12, it.color, false))
				case itemPR:
					return u.prRow(gtx, it.pr)
				case itemTree:
					return u.treeRow(gtx, it.tree)
				}
				return u.commitRow(gtx, s, it.row, lanes, byBranch, trees)
			})
		}),
	)
}

// visibleLanes sizes the graph column to the widest row on screen (as of the
// last frame, plus a screenful either side), not the widest of all of
// history, so a busy stretch far down does not push every subject right.
func (u *ui) visibleLanes(s *Snapshot, items []item) int {
	first, n := u.list.Position.First, u.list.Position.Count
	if n == 0 {
		n = 40
	}
	w := 1
	for i := max(first-n, 0); i < min(first+2*n, len(items)); i++ {
		if items[i].kind == itemCommit {
			w = max(w, s.Rows[items[i].row].Width)
		}
	}
	return min(w, maxLanes)
}

func (u *ui) header(gtx layout.Context, s *Snapshot) layout.Dimensions {
	for i := range u.tabs {
		if u.tabs[i].Clicked(gtx) && i != s.Index {
			log.Printf("tab %d clicked", i)
			u.m.Select(i)
		}
	}
	repos := u.m.Repos()
	children := make([]layout.FlexChild, 0, len(repos)+2)
	for i, r := range repos {
		i, r := i, r
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sel := i == s.Index
			return u.tabs[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				c := colDim
				if sel {
					c = colText
				} else if u.tabs[i].Hovered() {
					c = colText
				}
				d := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(8), Bottom: unit.Dp(8)}.Layout(gtx, u.text(r.Name, 12, c, sel))
				if sel {
					bar := image.Rect(gtx.Dp(8), d.Size.Y-gtx.Dp(2), d.Size.X-gtx.Dp(8), d.Size.Y)
					paint.FillShape(gtx.Ops, colAccent, clip.Rect(bar).Op())
				}
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			})
		}))
	}
	children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
	}))
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		msg, c := u.status(gtx, s)
		return layout.Inset{Right: unit.Dp(12)}.Layout(gtx, u.text(msg, 11, c, false))
	}))
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

func (u *ui) status(gtx layout.Context, s *Snapshot) (string, color.NRGBA) {
	if u.toast != "" && gtx.Now.Sub(u.toastAt) < 2*time.Second {
		gtx.Execute(op.InvalidateCmd{At: u.toastAt.Add(2 * time.Second)})
		return u.toast, colGood
	}
	if s.FetchErr != "" {
		return trim(s.FetchErr, 60), colBad
	}
	if !s.FetchedAt.IsZero() {
		if a := age(s.FetchedAt, gtx.Now); a != "now" {
			return "fetched " + a + " ago", colFaint
		}
		return "fetched just now", colFaint
	}
	if !s.LoadedAt.IsZero() {
		return "local", colFaint
	}
	return "loading…", colFaint
}

func (u *ui) btn(m map[string]*widget.Clickable, key string) *widget.Clickable {
	b, ok := m[key]
	if !ok {
		if len(m) > 4000 {
			clear(m)
		}
		b = new(widget.Clickable)
		m[key] = b
	}
	return b
}

// hoverRow lays out a full-width clickable row with a hover wash.
func hoverRow(gtx layout.Context, b *widget.Clickable, h int, w layout.Widget) layout.Dimensions {
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
		if b.Hovered() {
			paint.FillShape(gtx.Ops, colHover, clip.Rect{Max: gtx.Constraints.Max}.Op())
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return w(gtx)
	})
}

func (u *ui) openPR(p PR) {
	if strings.HasPrefix(p.URL, "https://github.com/") {
		go func() { _ = openURL(p.URL) }()
	}
}

func (u *ui) prRow(gtx layout.Context, p PR) layout.Dimensions {
	b := u.btn(u.prBtn, fmt.Sprint("list", p.Number))
	if b.Clicked(gtx) {
		u.openPR(p)
	}
	return hoverRow(gtx, b, gtx.Dp(rowH), func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return dotW(gtx, ciColor(p.CI()), 8) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, u.text(fmt.Sprintf("#%d", p.Number), 12, colText, true))
				}),
				layout.Flexed(1, u.text(p.Title, 12, colText, false)),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, u.text(p.HeadRefName+" → "+p.BaseRefName, 11, colDim, false))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !p.IsDraft {
						return layout.Dimensions{}
					}
					return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, u.text("draft", 11, colFaint, false))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					rv := p.Review()
					if rv == "" {
						return layout.Dimensions{}
					}
					c := colDim
					switch p.ReviewDecision {
					case "APPROVED":
						c = colGood
					case "CHANGES_REQUESTED":
						c = colBad
					}
					return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, u.text(rv, 11, c, false))
				}),
			)
		})
	})
}

func (u *ui) treeRow(gtx layout.Context, w Worktree) layout.Dimensions {
	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		branch := w.Branch
		if w.Detached || branch == "" {
			branch = "detached " + short(w.Head)
		}
		var flags []string
		if w.Main {
			flags = append(flags, "main")
		}
		if w.Locked {
			flags = append(flags, "locked")
		}
		if w.Prunable {
			flags = append(flags, "prunable")
		}
		dirty, dc := "", colFaint
		switch {
		case w.Dirty > 0:
			dirty, dc = fmt.Sprintf("%d changed", w.Dirty), colWarn
		case w.Dirty == 0:
			dirty, dc = "clean", colGood
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return dotW(gtx, colTree, 8) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(10)}.Layout(gtx, u.text(w.Name(), 12, colText, true))
			}),
			layout.Rigid(u.text(branch, 12, colDim, false)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, u.text(dirty, 11, dc, false))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if len(flags) == 0 {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, u.text(strings.Join(flags, " · "), 11, colFaint, false))
			}),
			layout.Flexed(1, u.text("  "+w.Path, 11, colFaint, false)),
		)
	})
}

func (u *ui) commitRow(gtx layout.Context, s *Snapshot, i, lanes int, byBranch map[string][]PR, trees map[string][]Worktree) layout.Dimensions {
	r := s.Rows[i]
	b := u.btn(u.rowBtn, r.Hash)
	if b.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(r.Hash))})
		u.toast, u.toastAt = "copied "+short(r.Hash), gtx.Now
	}
	head := false
	for _, ref := range r.Refs {
		if ref.Kind == RefHead || ref.Kind == RefDetached {
			head = true
		}
	}
	h := gtx.Dp(rowH)
	return hoverRow(gtx, b, h, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return graphCell(gtx, r, lanes, h, head) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.chips(gtx, r, byBranch, trees) }),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				c := colText
				if len(r.Parents) > 1 {
					c = colDim
				}
				return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, u.text(r.Subject, 12, c, head))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, u.text(short(r.Hash), 11, colFaint, false))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Dp(42)
				return layout.Inset{Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, u.text(age(r.Time, gtx.Now), 11, colDim, false))
				})
			}),
		)
	})
}

// chips are the labels after the graph: worktrees, refs, then PR badges.
func (u *ui) chips(gtx layout.Context, r Row, byBranch map[string][]PR, trees map[string][]Worktree) layout.Dimensions {
	lane := laneColor(r.Color)
	var ws []layout.FlexChild
	add := func(label string, fg, bg, border color.NRGBA, bold bool, onClick *widget.Clickable) {
		ws = append(ws, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				w := func(gtx layout.Context) layout.Dimensions { return u.pill(gtx, label, fg, bg, border, bold) }
				if onClick != nil {
					return onClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						pointer.CursorPointer.Add(gtx.Ops)
						return w(gtx)
					})
				}
				return w(gtx)
			})
		}))
	}
	n := 0
	for _, w := range trees[r.Hash] {
		if w.Main && !w.Detached {
			continue // HEAD's own ref already marks it
		}
		label := "wt " + w.ShortName(mainName(u.m.Snapshot().Worktrees))
		if w.Dirty > 0 {
			label += fmt.Sprintf(" +%d", w.Dirty)
		}
		add(label, colTree, alpha(colTree, 0x22), alpha(colTree, 0x90), false, nil)
		n++
	}
	refs := shownRefs(r.Refs)
	for _, ref := range refs {
		if n >= maxChips {
			add(fmt.Sprintf("+%d", len(refs)-n), colDim, color.NRGBA{}, colEdge, false, nil)
			break
		}
		switch ref.Kind {
		case RefHead:
			add(ref.Name, colText, alpha(lane, 0x66), colText, true, nil)
		case RefDetached:
			add("HEAD", colText, color.NRGBA{}, colText, true, nil)
		case RefLocal:
			add(ref.Name, colText, alpha(lane, 0x44), color.NRGBA{}, false, nil)
		case RefRemote:
			add(ref.Name, colDim, color.NRGBA{}, alpha(lane, 0x90), false, nil)
		case RefTag:
			add(ref.Name, colTag, alpha(colTag, 0x22), color.NRGBA{}, false, nil)
		}
		n++
	}
	for _, p := range rowPRs(r.Refs, byBranch) {
		p := p
		b := u.btn(u.prBtn, fmt.Sprint(r.Hash, p.Number))
		if b.Clicked(gtx) {
			u.openPR(p)
		}
		label := fmt.Sprintf("PR #%d", p.Number)
		if p.IsDraft {
			label += " draft"
		}
		c := ciColor(p.CI())
		add(label, c, alpha(c, 0x26), alpha(c, 0xa0), true, b)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, ws...)
}

func (u *ui) pill(gtx layout.Context, label string, fg, bg, border color.NRGBA, bold bool) layout.Dimensions {
	m := op.Record(gtx.Ops)
	d := layout.Inset{Left: unit.Dp(5), Right: unit.Dp(5), Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(gtx, u.text(label, 11, fg, bold))
	call := m.Stop()
	rect := image.Rectangle{Max: d.Size}
	rr := gtx.Dp(4)
	if bg.A > 0 {
		paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, rr).Op(gtx.Ops))
	}
	if border.A > 0 {
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: clip.UniformRRect(rect, rr).Path(gtx.Ops), Width: 1}.Op())
	}
	call.Add(gtx.Ops)
	return d
}

// graphCell draws one row of the lane graph: its lines, then its dot.
func graphCell(gtx layout.Context, r Row, lanes, h int, head bool) layout.Dimensions {
	lw := float32(gtx.Dp(laneW))
	size := image.Pt(int(lw)*lanes+gtx.Dp(6), h)
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	x := func(i int) float32 { return lw*float32(i) + lw/2 + float32(gtx.Dp(4)) }
	y := func(p Pos) float32 {
		switch p {
		case Top:
			return 0
		case Mid:
			return float32(h) / 2
		}
		return float32(h)
	}
	width := float32(gtx.Dp(1.6))
	for _, sg := range r.Segs {
		a := f32.Pt(x(sg.From), y(sg.Y0))
		b := f32.Pt(x(sg.To), y(sg.Y1))
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(a)
		if a.X == b.X {
			p.LineTo(b)
		} else {
			my := (a.Y + b.Y) / 2
			p.CubeTo(f32.Pt(a.X, my), f32.Pt(b.X, my), b)
		}
		paint.FillShape(gtx.Ops, laneColor(sg.Color), clip.Stroke{Path: p.End(), Width: width}.Op())
	}
	cx, cy := int(x(r.Col)), h/2
	rad := gtx.Dp(4)
	if len(r.Parents) > 1 {
		rad = gtx.Dp(3)
	}
	c := laneColor(r.Color)
	if head {
		ring := rad + gtx.Dp(2)
		paint.FillShape(gtx.Ops, colText, clip.Ellipse{Min: image.Pt(cx-ring, cy-ring), Max: image.Pt(cx+ring, cy+ring)}.Op(gtx.Ops))
	}
	paint.FillShape(gtx.Ops, c, clip.Ellipse{Min: image.Pt(cx-rad, cy-rad), Max: image.Pt(cx+rad, cy+rad)}.Op(gtx.Ops))
	return layout.Dimensions{Size: size}
}

func dotW(gtx layout.Context, c color.NRGBA, dp unit.Dp) layout.Dimensions {
	d := gtx.Dp(dp)
	paint.FillShape(gtx.Ops, c, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
	return layout.Dimensions{Size: image.Pt(d, d)}
}

func (u *ui) text(s string, sp float32, c color.NRGBA, bold bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(u.th, unit.Sp(sp), s)
		l.Color = c
		l.MaxLines = 1
		if bold {
			l.Font.Weight = font.SemiBold
		}
		return l.Layout(gtx)
	}
}

func short(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

func trim(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
