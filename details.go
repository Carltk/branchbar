package main

import (
	"fmt"
	"image/color"
	"strings"
	"time"
)

// The right-click details card: a title, key/value lines, and up to a couple
// of actions. Built from the snapshot when it opens; a commit's message and
// diffstat arrive a moment later from git.

type cardLine struct {
	Key, Val string
	Col      color.NRGBA // the value's colour; zero is the default text colour
}

type cardAction struct {
	Label string
	Do    func()
}

type card struct {
	Title   string
	Lines   []cardLine
	Actions []cardAction
	Hash    string // a commit card's commit, for the message and diffstat read
}

func (c *card) add(k, v string, col ...color.NRGBA) {
	l := cardLine{Key: k, Val: v}
	if len(col) > 0 {
		l.Col = col[0]
	}
	c.Lines = append(c.Lines, l)
}

// when is an absolute local time with the relative age after it.
func when(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	a := age(t, now)
	if a != "now" {
		a += " ago"
	}
	return t.Local().Format("Mon 2 Jan 2006 15:04") + "  ·  " + a
}

// trackWords is a branch's standing on the remote, spelled out.
func trackWords(t Track, ok bool) (string, color.NRGBA) {
	switch {
	case !ok:
		return "", colDim
	case t.Gone:
		return "its remote branch was deleted (merged and cleaned up, usually)", colFaint
	case t.Local():
		return "only on this machine, never pushed", colWarn
	case t.Synced():
		return "in sync with " + t.Upstream, colGood
	}
	var p []string
	if t.Ahead > 0 {
		p = append(p, plural(t.Ahead, "commit")+" not pushed")
	}
	if t.Behind > 0 {
		p = append(p, plural(t.Behind, "commit")+" to pull")
	}
	c := colAccent
	if t.Ahead > 0 {
		c = colWarn
	}
	return strings.Join(p, ", ") + " (vs " + t.Upstream + ")", c
}

func plural(n int, w string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", w)
	}
	return fmt.Sprintf("%d %ss", n, w)
}

func ciWords(c CI) string {
	switch c {
	case CIPass:
		return "passing"
	case CIPending:
		return "running"
	case CIFail:
		return "failing"
	}
	return "no checks"
}

// checkState is one check's result in a word, and its colour.
func checkState(typ, status, conclusion, state string) (string, color.NRGBA) {
	if strings.EqualFold(typ, "StatusContext") {
		switch strings.ToUpper(state) {
		case "SUCCESS":
			return "passed", colGood
		case "FAILURE", "ERROR":
			return strings.ToLower(state), colBad
		}
		return "pending", colWarn
	}
	if !strings.EqualFold(status, "COMPLETED") {
		return "running", colWarn
	}
	switch strings.ToUpper(conclusion) {
	case "SUCCESS":
		return "passed", colGood
	case "NEUTRAL", "SKIPPED":
		return strings.ToLower(conclusion), colDim
	case "":
		return "done", colDim
	}
	return strings.ToLower(strings.ReplaceAll(conclusion, "_", " ")), colBad
}

const maxChecks = 8

func prCard(p PR, s *Snapshot, now time.Time) *card {
	c := &card{Title: fmt.Sprintf("PR #%d  %s", p.Number, p.Title)}
	if p.Author.Login != "" {
		c.add("Author", p.Author.Login)
	}
	head := p.HeadRefName
	if p.IsCrossRepo {
		head += " (from a fork)"
	}
	c.add("Branch", head+"  →  "+p.BaseRefName)
	state := "open"
	if p.IsDraft {
		state = "draft"
	}
	c.add("State", state)
	if r := p.Review(); r != "" {
		rc := colDim
		switch p.ReviewDecision {
		case "APPROVED":
			rc = colGood
		case "CHANGES_REQUESTED":
			rc = colBad
		}
		c.add("Review", r, rc)
	}
	c.add("Checks", ciWords(p.CI()), ciColor(p.CI()))
	for i, ch := range p.Checks {
		if i == maxChecks {
			c.add("", fmt.Sprintf("… %d more", len(p.Checks)-i), colFaint)
			break
		}
		name := ch.Name
		if name == "" {
			name = ch.Context
		}
		if name == "" {
			name = "check"
		}
		st, col := checkState(ch.Type, ch.Status, ch.Conclusion, ch.State)
		c.add("", name+": "+st, col)
	}
	if p.ChangedFiles > 0 || p.Additions > 0 || p.Deletions > 0 {
		c.add("Size", fmt.Sprintf("%s  +%d −%d", plural(p.ChangedFiles, "file"), p.Additions, p.Deletions))
	}
	if !p.CreatedAt.IsZero() {
		c.add("Opened", when(p.CreatedAt, now))
	}
	if !p.UpdatedAt.IsZero() && !p.UpdatedAt.Equal(p.CreatedAt) {
		c.add("Updated", when(p.UpdatedAt, now))
	}
	if len(p.Labels) > 0 {
		var ls []string
		for _, l := range p.Labels {
			ls = append(ls, l.Name)
		}
		c.add("Labels", strings.Join(ls, ", "))
	}
	if !p.IsCrossRepo {
		if t, ok := s.Tracks[p.HeadRefName]; ok && s.HasRemote {
			w, col := trackWords(t, ok)
			c.add("Local copy", w, col)
		}
	}
	c.add("URL", p.URL, colFaint)
	return c
}

func treeCard(w Worktree, s *Snapshot, now time.Time) *card {
	c := &card{Title: "Worktree  " + w.Name()}
	c.add("Path", w.Path)
	switch {
	case w.Bare:
		c.add("Branch", "bare repo")
	case w.Detached || w.Branch == "":
		c.add("Branch", "detached at "+short(w.Head))
	default:
		c.add("Branch", w.Branch)
		if t, ok := s.Tracks[w.Branch]; ok && s.HasRemote {
			txt, col := trackWords(t, ok)
			c.add("Remote", txt, col)
		}
	}
	for _, r := range s.Rows {
		if r.Hash == w.Head {
			c.add("HEAD", short(r.Hash)+"  "+r.Subject)
			c.add("", r.Author+"  ·  "+when(r.Time, now), colDim)
			break
		}
	}
	switch {
	case w.Dirty > 0:
		c.add("Changes", plural(w.Dirty, "changed file"), colWarn)
	case w.Dirty == 0:
		c.add("Changes", "clean", colGood)
	}
	var flags []string
	if w.Main {
		flags = append(flags, "main working tree")
	}
	if w.Locked {
		flags = append(flags, "locked")
	}
	if w.Prunable {
		flags = append(flags, "prunable (its folder is gone)")
	}
	if len(flags) > 0 {
		c.add("Flags", strings.Join(flags, ", "))
	}
	return c
}

// commitCard covers everything on one row of the graph: the commit and every
// branch, remote, tag, worktree and PR pinned to it.
func commitCard(r Row, s *Snapshot, byBranch map[string][]PR, trees map[string][]Worktree, now time.Time) *card {
	c := &card{Title: r.Subject, Hash: r.Hash}
	c.add("Commit", r.Hash)
	c.add("Author", r.Author+"  ·  "+when(r.Time, now))
	switch len(r.Parents) {
	case 0:
		c.add("Parents", "none (first commit)")
	default:
		var ps []string
		for _, p := range r.Parents {
			ps = append(ps, short(p))
		}
		label := strings.Join(ps, ", ")
		if len(r.Parents) > 1 {
			label += "  (merge)"
		}
		c.add("Parents", label)
	}
	if s.HasRemote {
		if s.Unpushed[r.Hash] {
			c.add("Pushed", "no, this commit is on no remote branch", colWarn)
		} else {
			c.add("Pushed", "yes, on a remote branch", colGood)
		}
	}
	var remotes, tags []string
	for _, ref := range r.Refs {
		switch ref.Kind {
		case RefHead, RefLocal:
			name := ref.Name
			if ref.Kind == RefHead {
				name += "  (checked out)"
			}
			c.add("Branch", name)
			if t, ok := s.Tracks[ref.Name]; ok && s.HasRemote {
				w, col := trackWords(t, ok)
				c.add("", w, col)
			}
		case RefDetached:
			c.add("HEAD", "detached here")
		case RefRemote:
			remotes = append(remotes, ref.Name)
		case RefTag:
			tags = append(tags, ref.Name)
		}
	}
	if len(remotes) > 0 {
		c.add("Remote", strings.Join(remotes, ", "))
	}
	if len(tags) > 0 {
		c.add("Tags", strings.Join(tags, ", "), colTag)
	}
	for _, w := range trees[r.Hash] {
		txt := w.Path
		if w.Dirty > 0 {
			txt += fmt.Sprintf("  ·  %d changed", w.Dirty)
		}
		c.add("Worktree", txt, colTree)
	}
	for _, p := range rowPRs(r.Refs, byBranch) {
		txt := fmt.Sprintf("#%d %s  ·  checks %s", p.Number, p.Title, ciWords(p.CI()))
		if rv := p.Review(); rv != "" {
			txt += "  ·  " + rv
		}
		c.add("PR", txt, ciColor(p.CI()))
	}
	return c
}

// showArgs reads a commit's full message and its diffstat against the first
// parent, split by a record separator.
func showArgs(hash string) []string {
	return []string{"-c", "log.showSignature=false", "show", "--first-parent", "--shortstat",
		"--no-color", "--format=%B%x1e", hash}
}

// parseShow splits showArgs output into the message body (subject line
// dropped: it is the card's title) and the shortstat line.
func parseShow(out string) (body, stat string) {
	msg, rest, _ := strings.Cut(out, recordSep)
	if _, b, ok := strings.Cut(strings.TrimSpace(msg), "\n"); ok {
		body = strings.TrimSpace(b)
	}
	return body, strings.TrimSpace(rest)
}

// withShow is c plus the message body and diffstat: a new card, since the
// one on screen is read without a lock.
func withShow(c *card, body, stat string) *card {
	n := *c
	n.Lines = append([]cardLine(nil), c.Lines...)
	if stat != "" {
		n.add("Changes", stat)
	}
	if body != "" {
		lines := strings.Split(body, "\n")
		if len(lines) > 12 {
			lines = append(lines[:12], "…")
		}
		n.add("Message", strings.Join(lines, "\n"), colDim)
	}
	return &n
}
