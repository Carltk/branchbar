package main

import (
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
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
	"github.com/ncruces/zenity"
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
	// escCloses lets Esc close a panel that has no chip of its own (the Linux
	// window, opened from the top-panel item).
	escCloses bool

	modal atomic.Bool            // a dialog of ours is up: do not dismiss the panel
	owner func() []zenity.Option // parents dialogs to our window, where the OS allows

	chipBtn  widget.Clickable
	tabs     []widget.Clickable
	tabTags  []int // right-click targets, one per tab
	tabList  layout.List
	addBtn   widget.Clickable
	barTag   int // right-click on the empty part of the tab bar
	panelTag int // every press in the panel, for its position
	list     widget.List
	rowBtn   map[string]*widget.Clickable
	prBtn    map[string]*widget.Clickable
	toast    atomic.Pointer[toast]

	// The right-click menu. menuFor is the tab it is for, -1 for the bar.
	menuOpen  bool
	menuFor   int
	menuPos   image.Point
	lastPress image.Point
	menuCatch int
	miRemove  widget.Clickable
	miOpen    widget.Clickable
	miAdd     widget.Clickable
	miQuit    widget.Clickable
	// quitInMenu puts Quit in this menu, where nothing else can quit: the
	// Linux top-panel item gets no right-click (GNOME's host only shows a
	// menu, and any menu would take the item's left click too).
	quitInMenu bool

	// The right-click details card; nil when closed. Written from git's
	// goroutine too (message and diffstat), so it is atomic.
	card      atomic.Pointer[card]
	cardPos   image.Point
	cardCatch int
	cardBtns  [2]widget.Clickable
	rowTags   map[string]*int // right-click targets for rows, by row key
	testCard  string          // BRANCHBAR_TEST_CARD, until the card opens

	lastWant image.Point
	lastOpen bool
}

func newUI(m *Model, faces []font.FontFace) *ui {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces))
	th.Palette.Fg = colText
	th.Palette.Bg = colBg
	th.Palette.ContrastBg = colAccent
	u := &ui{
		m: m, th: th,
		tabList: layout.List{Axis: layout.Horizontal},
		list:    widget.List{List: layout.List{Axis: layout.Vertical}},
		rowBtn:  map[string]*widget.Clickable{},
		prBtn:   map[string]*widget.Clickable{},
		rowTags: map[string]*int{},
		quit:    func() { os.Exit(0) },
		owner:   func() []zenity.Option { return nil },
	}
	// Test hook: start with the right-click menu open on tab N (-1: the
	// bar), since injected clicks cannot reach an unfocused Gio window.
	if v := os.Getenv("BRANCHBAR_TEST_MENU"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			u.menuOpen, u.menuFor, u.menuPos = true, n, image.Pt(40, 36)
		}
	}
	// Test hook: open the details card for commit row N (c:N), worktree N
	// (w:N) or PR N (p:N) once the graph has loaded.
	u.testCard = os.Getenv("BRANCHBAR_TEST_CARD")
	return u
}

// openTestCard opens the BRANCHBAR_TEST_CARD card once there is data for it.
func (u *ui) openTestCard(s *Snapshot, byBranch map[string][]PR, trees map[string][]Worktree, now time.Time) {
	kind, num, _ := strings.Cut(u.testCard, ":")
	n, err := strconv.Atoi(num)
	if err != nil || len(s.Rows) == 0 {
		return
	}
	var c *card
	switch {
	case kind == "c" && n < len(s.Rows):
		c = commitCard(s.Rows[n], s, byBranch, trees, now)
	case kind == "w" && n < len(s.Worktrees) && s.Worktrees[n].Dirty >= 0:
		c = treeCard(s.Worktrees[n], s, now)
		c.Actions = []cardAction{{"Open folder", func() {}}}
	case kind == "p" && n < len(s.PRs):
		c = prCard(s.PRs[n], s, now)
		c.Actions = []cardAction{{"Open on GitHub", func() {}}}
	default:
		return
	}
	u.testCard = ""
	u.cardPos = image.Pt(120, 140)
	u.card.Store(c)
	if c.Hash != "" {
		go u.fillCommit(c, s.Repo.Path)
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
			// The shell may have trimmed the height to keep the panel on screen.
			h := min(gtx.Dp(panelH), gtx.Constraints.Max.Y-top)
			pgtx.Constraints = layout.Exact(image.Pt(max(gtx.Dp(panelW), chip.X), h))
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
		if e, ok := ev.(key.Event); ok && e.State == key.Press && u.card.Load() != nil {
			u.card.Store(nil)
			gtx.Execute(op.InvalidateCmd{})
			continue
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press && u.menuOpen {
			u.menuOpen = false
			gtx.Execute(op.InvalidateCmd{})
			continue
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press && (u.showChip || u.escCloses) {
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
							return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, u.text(chipName(s), 12, colText, true))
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
	t, c := prSummary(s)
	return u.text(t, 12, c, false)
}

// prSummary is the chip's PR part and its colour: the count, coloured by the
// worst CI result among the open PRs. The in-window chip and the Linux
// top-panel item both draw it.
func prSummary(s *Snapshot) (string, color.NRGBA) {
	switch {
	case s.PRErr != "":
		return "· PR ?", colFaint
	case !s.PRsLoaded:
		return "· …", colFaint
	}
	worst := CINone
	for _, p := range s.PRs {
		worst = max(worst, p.CI())
	}
	c := colDim
	if len(s.PRs) > 0 && worst != CINone {
		c = ciColor(worst)
	}
	return fmt.Sprintf("· %d PR", len(s.PRs)), c
}

// chipName is the repo name the chip shows.
func chipName(s *Snapshot) string {
	if s.Repo.Name == "" {
		return "BranchBar"
	}
	return s.Repo.Name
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
	if e := u.m.ConfigError(); e != "" {
		return []item{{kind: itemNote, text: "Can't read " + configPath() + ": " + e, color: colBad}}
	}
	if len(u.m.Repos()) == 0 || s.Index < 0 {
		return []item{{kind: itemNote, text: "No repos yet. Click + above to add one.", color: colDim}}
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
	// Every press in the panel, read before the tabs read theirs, so a
	// right-click on a tab knows where to put the menu.
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &u.panelTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			u.lastPress = e.Position.Round()
		}
	}
	items := u.items(s)
	byBranch := prsByBranch(s.PRs)
	trees := worktreesAt(s.Worktrees)
	lanes := u.visibleLanes(s, items)
	if u.testCard != "" {
		u.openTestCard(s, byBranch, trees, gtx.Now)
	}
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.header(gtx, s) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(gtx.Constraints.Max.X, 1)
			paint.FillShape(gtx.Ops, colEdge, clip.Rect{Max: sz}.Op())
			return layout.Dimensions{Size: sz}
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			// A scrollbar too: with "scroll inactive windows" off, the wheel
			// never reaches a window that does not take focus.
			return material.List(u.th, &u.list).Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
				it := items[i]
				switch it.kind {
				case itemHeader:
					return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(3), Left: unit.Dp(10)}.Layout(gtx, u.text(it.text, 11, colDim, true))
				case itemNote:
					return layout.UniformInset(unit.Dp(12)).Layout(gtx, u.text(it.text, 12, it.color, false))
				case itemPR:
					p := it.pr
					tag := u.rowTag(fmt.Sprint("pr", p.Number))
					u.detailsOn(gtx, tag, func() *card {
						c := prCard(p, s, gtx.Now)
						c.Actions = []cardAction{{"Open on GitHub", func() { u.openPR(p) }}}
						return c
					})
					d := u.prRow(gtx, p)
					rightArea(gtx, tag, d.Size)
					return d
				case itemTree:
					w := it.tree
					tag := u.rowTag("wt" + w.Path)
					u.detailsOn(gtx, tag, func() *card {
						c := treeCard(w, s, gtx.Now)
						if !w.Prunable {
							c.Actions = []cardAction{{"Open folder", func() { _ = openFolder(filepath.FromSlash(w.Path)) }}}
						}
						return c
					})
					d := u.treeRow(gtx, s, w)
					rightArea(gtx, tag, d.Size)
					return d
				}
				r := s.Rows[it.row]
				tag := u.rowTag(r.Hash)
				u.detailsOn(gtx, tag, func() *card {
					c := commitCard(r, s, byBranch, trees, gtx.Now)
					for _, p := range rowPRs(r.Refs, byBranch) {
						c.Actions = append(c.Actions, cardAction{fmt.Sprintf("Open PR #%d", p.Number), func() { u.openPR(p) }})
					}
					return c
				})
				d := u.commitRow(gtx, s, it.row, lanes, byBranch, trees)
				rightArea(gtx, tag, d.Size)
				return d
			})
		}),
	)
	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, &u.panelTag)
	pass.Pop()
	area.Pop()
	if u.menuOpen {
		u.menu(gtx, dims.Size)
	}
	if u.card.Load() != nil {
		u.drawCard(gtx, dims.Size)
	}
	return dims
}

// rowTag is the right-click target for one row, made on first use.
func (u *ui) rowTag(key string) *int {
	t, ok := u.rowTags[key]
	if !ok {
		if len(u.rowTags) > 4000 {
			clear(u.rowTags)
		}
		t = new(int)
		u.rowTags[key] = t
	}
	return t
}

// detailsOn opens the card build makes when tag gets a right-click.
func (u *ui) detailsOn(gtx layout.Context, tag *int, build func() *card) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press})
		if !ok {
			return
		}
		e, ok := ev.(pointer.Event)
		if !ok || !e.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		c := build()
		u.menuOpen = false
		u.cardPos = u.lastPress
		u.card.Store(c)
		if c.Hash != "" {
			go u.fillCommit(c, u.m.Snapshot().Repo.Path)
		}
		gtx.Execute(op.InvalidateCmd{})
	}
}

// fillCommit adds the commit's message and diffstat to card c, if c is
// still the one showing.
func (u *ui) fillCommit(c *card, repo string) {
	out, err := git(repo, 10*time.Second, showArgs(c.Hash)...)
	if err != nil {
		return
	}
	body, stat := parseShow(string(out))
	if u.card.CompareAndSwap(c, withShow(c, body, stat)) {
		u.m.notify()
	}
}

// rightArea marks the area just laid out (size d) as tag's, letting presses
// through to whatever is beneath.
func rightArea(gtx layout.Context, tag *int, d image.Point) {
	area := clip.Rect{Max: d}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, tag)
	pass.Pop()
	area.Pop()
}

const cardW = 470

// drawCard draws the details card over the panel. A press anywhere else in
// the panel closes it.
func (u *ui) drawCard(gtx layout.Context, panel image.Point) {
	c := u.card.Load()
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &u.cardCatch, Kinds: pointer.Press}); !ok {
			break
		}
		u.card.Store(nil)
	}
	for i := range c.Actions {
		if i < len(u.cardBtns) && u.cardBtns[i].Clicked(gtx) {
			u.card.Store(nil)
			go c.Actions[i].Do()
		}
	}
	if u.card.Load() == nil {
		gtx.Execute(op.InvalidateCmd{})
		return
	}

	catch := clip.Rect{Max: panel}.Push(gtx.Ops)
	event.Op(gtx.Ops, &u.cardCatch)
	catch.Pop()

	keyW := gtx.Dp(70)
	var rows []layout.FlexChild
	rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, u.text(trim(c.Title, 120), 13, colText, true))
	}))
	for _, l := range c.Lines {
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = keyW, keyW
						return u.text(l.Key, 11, colFaint, false)(gtx)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						col := l.Col
						if col.A == 0 {
							col = colText
						}
						return u.text(l.Val, 11.5, col, false)(gtx)
					}),
				)
			})
		}))
	}
	if len(c.Actions) > 0 {
		var bs []layout.FlexChild
		for i, a := range c.Actions {
			if i >= len(u.cardBtns) {
				break
			}
			b := &u.cardBtns[i]
			bs = append(bs, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						pointer.CursorPointer.Add(gtx.Ops)
						bg := alpha(colAccent, 0x26)
						if b.Hovered() {
							bg = alpha(colAccent, 0x50)
						}
						return u.pill(gtx, a.Label, "", colText, colText, bg, alpha(colAccent, 0xa0), false)
					})
				})
			}))
		}
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{}.Layout(gtx, bs...)
			})
		}))
	}

	rec := op.Record(gtx.Ops)
	cgtx := gtx
	w := min(gtx.Dp(cardW), panel.X-gtx.Dp(8))
	cgtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, panel.Y)}
	d := layout.UniformInset(unit.Dp(10)).Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
	call := rec.Stop()

	pos := u.cardPos.Add(image.Pt(gtx.Dp(8), gtx.Dp(4)))
	pos.X = max(min(pos.X, panel.X-d.Size.X-2), 0)
	pos.Y = max(min(pos.Y, panel.Y-d.Size.Y-2), 0)
	defer op.Offset(pos).Push(gtx.Ops).Pop()
	rect := image.Rectangle{Max: d.Size}
	rr := gtx.Dp(6)
	paint.FillShape(gtx.Ops, colChip, clip.UniformRRect(rect, rr).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, colEdge, clip.Stroke{Path: clip.UniformRRect(rect, rr).Path(gtx.Ops), Width: 1}.Op())
	// The card itself swallows presses, so clicking on it keeps it open.
	block := clip.Rect(rect).Push(gtx.Ops)
	event.Op(gtx.Ops, &u.cardPos)
	block.Pop()
	call.Add(gtx.Ops)
}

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
	repos := u.m.Repos()
	for len(u.tabs) < len(repos) {
		u.tabs = append(u.tabs, widget.Clickable{})
		u.tabTags = append(u.tabTags, 0)
	}
	for i := range repos {
		if u.tabs[i].Clicked(gtx) && i != s.Index {
			log.Printf("tab %d clicked", i)
			u.m.Select(i)
		}
		u.rightClick(gtx, &u.tabTags[i], i)
	}
	u.rightClick(gtx, &u.barTag, -1)
	if u.addBtn.Clicked(gtx) {
		go u.addRepo()
	}

	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			// The bar itself catches right-clicks between and after the tabs.
			bar := clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, gtx.Dp(34))}.Push(gtx.Ops)
			event.Op(gtx.Ops, &u.barTag)
			bar.Pop()
			return u.tabList.Layout(gtx, len(repos)+1, func(gtx layout.Context, i int) layout.Dimensions {
				if i == len(repos) {
					return u.addBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						c := colDim
						if u.addBtn.Hovered() {
							c = colText
						}
						pointer.CursorPointer.Add(gtx.Ops)
						return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, u.text("+", 15, c, true))
					})
				}
				return u.tab(gtx, repos[i], i, i == s.Index)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			msg, c := u.status(gtx, s)
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(12)}.Layout(gtx, u.text(msg, 11, c, false))
		}),
	)
}

func (u *ui) tab(gtx layout.Context, r Repo, i int, sel bool) layout.Dimensions {
	return u.tabs[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		c := colDim
		if sel || u.tabs[i].Hovered() {
			c = colText
		}
		d := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(8), Bottom: unit.Dp(8)}.Layout(gtx, u.text(r.Name, 12, c, sel))
		if sel {
			bar := image.Rect(gtx.Dp(8), d.Size.Y-gtx.Dp(2), d.Size.X-gtx.Dp(8), d.Size.Y)
			paint.FillShape(gtx.Ops, colAccent, clip.Rect(bar).Op())
		}
		pointer.CursorPointer.Add(gtx.Ops)
		// Over the tab, passing presses through to its button, so a
		// right-click reaches the menu and a left-click the tab.
		area := clip.Rect{Max: d.Size}.Push(gtx.Ops)
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &u.tabTags[i])
		pass.Pop()
		area.Pop()
		return d
	})
}

// rightClick opens the menu for tab i (-1: the bar) on a secondary press.
func (u *ui) rightClick(gtx layout.Context, tag *int, i int) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press})
		if !ok {
			return
		}
		e, ok := ev.(pointer.Event)
		if !ok || !e.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		// A tab's press also reaches the bar beneath it; the tab wins.
		if i < 0 && u.menuOpen && u.menuFor >= 0 {
			continue
		}
		u.menuOpen, u.menuFor, u.menuPos = true, i, u.lastPress
		u.card.Store(nil)
		gtx.Execute(op.InvalidateCmd{})
	}
}

// menu draws the right-click menu over the panel. A press anywhere else in
// the panel closes it.
func (u *ui) menu(gtx layout.Context, panel image.Point) {
	repos := u.m.Repos()
	if u.menuFor >= len(repos) {
		u.menuOpen = false
		return
	}
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &u.menuCatch, Kinds: pointer.Press}); !ok {
			break
		}
		u.menuOpen = false
	}
	if u.miRemove.Clicked(gtx) && u.menuFor >= 0 {
		r := repos[u.menuFor]
		u.menuOpen = false
		if err := u.m.RemoveRepo(u.menuFor); err != nil {
			u.note(err.Error(), colBad, gtx.Now)
		} else {
			u.note("removed "+r.Name+" from the list", colGood, gtx.Now)
		}
	}
	if u.miOpen.Clicked(gtx) && u.menuFor >= 0 {
		dir := repos[u.menuFor].Path
		u.menuOpen = false
		go func() { _ = openFolder(dir) }()
	}
	if u.miAdd.Clicked(gtx) {
		u.menuOpen = false
		go u.addRepo()
	}
	if u.miQuit.Clicked(gtx) {
		u.menuOpen = false
		go u.quit()
	}
	if !u.menuOpen {
		gtx.Execute(op.InvalidateCmd{})
		return
	}

	catch := clip.Rect{Max: panel}.Push(gtx.Ops)
	event.Op(gtx.Ops, &u.menuCatch)
	catch.Pop()

	type entry struct {
		b     *widget.Clickable
		label string
	}
	var es []entry
	if u.menuFor >= 0 {
		es = append(es, entry{&u.miRemove, "Remove " + repos[u.menuFor].Name + " from list"}, entry{&u.miOpen, "Open folder"})
	}
	es = append(es, entry{&u.miAdd, "Add repo…"})
	if u.quitInMenu {
		es = append(es, entry{&u.miQuit, "Quit BranchBar"})
	}

	rec := op.Record(gtx.Ops)
	mgtx := gtx
	mgtx.Constraints = layout.Constraints{Max: panel}
	children := make([]layout.FlexChild, len(es))
	for i, e := range es {
		children[i] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return e.b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Dp(180)
				r := op.Record(gtx.Ops)
				d := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(14), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, u.text(e.label, 12, colText, false))
				call := r.Stop()
				if e.b.Hovered() {
					paint.FillShape(gtx.Ops, alpha(colAccent, 0x40), clip.Rect{Max: d.Size}.Op())
				}
				call.Add(gtx.Ops)
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			})
		})
	}
	d := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(mgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
	call := rec.Stop()

	pos := u.menuPos
	pos.X = max(min(pos.X, panel.X-d.Size.X-2), 0)
	pos.Y = max(min(pos.Y, panel.Y-d.Size.Y-2), 0)
	defer op.Offset(pos).Push(gtx.Ops).Pop()
	rect := image.Rectangle{Max: d.Size}
	rr := gtx.Dp(6)
	paint.FillShape(gtx.Ops, colChip, clip.UniformRRect(rect, rr).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, colEdge, clip.Stroke{Path: clip.UniformRRect(rect, rr).Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
}

type toast struct {
	text string
	col  color.NRGBA
	at   time.Time
}

// note shows msg in the header for a few seconds. Safe from any goroutine.
func (u *ui) note(msg string, c color.NRGBA, now time.Time) {
	u.toast.Store(&toast{text: msg, col: c, at: now})
}

// addRepo asks for a folder and adds the repo it is in. The panel stays
// open while the dialog is up.
func (u *ui) addRepo() {
	u.modal.Store(true)
	defer u.modal.Store(false)
	opts := append([]zenity.Option{zenity.Directory(), zenity.Title("Add a git repo to BranchBar")}, u.owner()...)
	dir, err := zenity.SelectFile(opts...)
	if err != nil {
		if err != zenity.ErrCanceled {
			u.note(err.Error(), colBad, time.Now())
		}
		u.m.notify()
		return
	}
	name, err := u.m.AddRepo(dir)
	if err != nil {
		u.note(err.Error(), colBad, time.Now())
	} else {
		u.note("added "+name, colGood, time.Now())
	}
	u.m.notify()
}

func (u *ui) status(gtx layout.Context, s *Snapshot) (string, color.NRGBA) {
	if t := u.toast.Load(); t != nil && gtx.Now.Sub(t.at) < 4*time.Second {
		gtx.Execute(op.InvalidateCmd{At: t.at.Add(4 * time.Second)})
		return trim(t.text, 70), t.col
	}
	if s.FetchErr != "" {
		return trim(s.FetchErr, 60), colBad
	}
	msg := "loading…"
	switch {
	case !s.FetchedAt.IsZero():
		msg = "fetched just now"
		if a := age(s.FetchedAt, gtx.Now); a != "now" {
			msg = "fetched " + a + " ago"
		}
	case !s.LoadedAt.IsZero():
		msg = "local"
	}
	if n := len(s.Unpushed); n > 0 {
		msg += fmt.Sprintf(" · %d not pushed", n)
	}
	return msg, colFaint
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

func (u *ui) treeRow(gtx layout.Context, s *Snapshot, w Worktree) layout.Dimensions {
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
				if w.Detached || w.Branch == "" {
					return layout.Dimensions{}
				}
				x, xc := trackMark(s, w.Branch)
				if x == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, u.text(x, 11, xc, true))
			}),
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
		u.note("copied "+short(r.Hash), colGood, gtx.Now)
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
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return graphCell(gtx, r, lanes, h, head, s.Unpushed[r.Hash])
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.chips(gtx, s, r, byBranch, trees) }),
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
func (u *ui) chips(gtx layout.Context, s *Snapshot, r Row, byBranch map[string][]PR, trees map[string][]Worktree) layout.Dimensions {
	lane := laneColor(r.Color)
	var ws []layout.FlexChild
	add := func(label, extra string, fg, extraFg, bg, border color.NRGBA, bold bool, onClick *widget.Clickable) {
		ws = append(ws, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				w := func(gtx layout.Context) layout.Dimensions {
					return u.pill(gtx, label, extra, fg, extraFg, bg, border, bold)
				}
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
	type chip struct {
		label, extra            string
		fg, extraFg, bg, border color.NRGBA
		bold                    bool
		rank                    int
	}
	var cs []chip
	main := mainName(s.Worktrees)
	for _, ref := range shownRefs(r.Refs) {
		switch ref.Kind {
		case RefHead:
			x, xc := trackMark(s, ref.Name)
			cs = append(cs, chip{ref.Name, x, colText, xc, alpha(lane, 0x66), colText, true, 0})
		case RefDetached:
			cs = append(cs, chip{"HEAD", "", colText, colText, color.NRGBA{}, colText, true, 0})
		case RefLocal:
			x, xc := trackMark(s, ref.Name)
			cs = append(cs, chip{ref.Name, x, colText, xc, alpha(lane, 0x44), color.NRGBA{}, false, 1})
		case RefRemote:
			cs = append(cs, chip{ref.Name, "", colDim, colDim, color.NRGBA{}, alpha(lane, 0x90), false, 3})
		case RefTag:
			cs = append(cs, chip{ref.Name, "", colTag, colTag, alpha(colTag, 0x22), color.NRGBA{}, false, 4})
		}
	}
	for _, w := range trees[r.Hash] {
		if w.Main && !w.Detached {
			continue // HEAD's own ref already marks it
		}
		label := "wt " + w.ShortName(main)
		if w.Dirty > 0 {
			label += fmt.Sprintf(" +%d", w.Dirty)
		}
		cs = append(cs, chip{label, "", colTree, colTree, alpha(colTree, 0x22), alpha(colTree, 0x90), false, 2})
	}
	sort.SliceStable(cs, func(a, b int) bool { return cs[a].rank < cs[b].rank })
	for k, c := range cs {
		if k == maxChips && len(cs) > maxChips+1 {
			add(fmt.Sprintf("+%d", len(cs)-k), "", colDim, colDim, color.NRGBA{}, colEdge, false, nil)
			break
		}
		add(c.label, c.extra, c.fg, c.extraFg, c.bg, c.border, c.bold, nil)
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
		add(label, "", c, c, alpha(c, 0x26), alpha(c, 0xa0), true, b)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, ws...)
}

// pill is a rounded label; extra, when set, follows the label in its own
// colour (a branch's ↑2 ↓1).
func (u *ui) pill(gtx layout.Context, label, extra string, fg, extraFg, bg, border color.NRGBA, bold bool) layout.Dimensions {
	m := op.Record(gtx.Ops)
	d := layout.Inset{Left: unit.Dp(5), Right: unit.Dp(5), Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if extra == "" {
			return u.text(label, 11, fg, bold)(gtx)
		}
		return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
			layout.Rigid(u.text(label, 11, fg, bold)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(5)}.Layout(gtx, u.text(extra, 11, extraFg, true))
			}),
		)
	})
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

// trackMark is the mark after a local branch's name and its colour: amber
// for work not yet on the remote, blue for remote work not yet here, faint
// for a branch whose remote side was deleted. Nothing in a repo without a
// remote, where every branch would say "local".
func trackMark(s *Snapshot, branch string) (string, color.NRGBA) {
	t, ok := s.Tracks[branch]
	if !ok || !s.HasRemote {
		return "", colDim
	}
	switch {
	case t.Gone:
		return t.Label(), colFaint
	case t.Local() || t.Ahead > 0:
		return t.Label(), colWarn
	}
	return t.Label(), colAccent
}

// graphCell draws one row of the lane graph: its lines, then its dot. A
// commit on no remote branch (local is true) gets a hollow dot.
func graphCell(gtx layout.Context, r Row, lanes, h int, head, local bool) layout.Dimensions {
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
	if in := rad - gtx.Dp(1.6); local && in > 0 {
		paint.FillShape(gtx.Ops, colBg, clip.Ellipse{Min: image.Pt(cx-in, cy-in), Max: image.Pt(cx+in, cy+in)}.Op(gtx.Ops))
	}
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
