package main

import (
	"path/filepath"
	"strings"
	"time"
)

// Worktree is one entry of `git worktree list --porcelain`.
type Worktree struct {
	Path     string
	Head     string
	Branch   string // short name, "" when detached
	Main     bool   // the first entry: the repo's own working tree
	Detached bool
	Bare     bool
	Locked   bool
	Prunable bool
	Dirty    int // changed files; -1 when not read
}

// Name is how a worktree is labelled: its folder name.
func (w Worktree) Name() string { return filepath.Base(filepath.FromSlash(w.Path)) }

// ShortName drops the main worktree's folder name when it prefixes this
// one's ("WebFMS-alerts" beside "WebFMS" is "alerts").
func (w Worktree) ShortName(main string) string {
	n := w.Name()
	if main != "" && !w.Main {
		for _, sep := range []string{"-", "_", "."} {
			if s, ok := strings.CutPrefix(n, main+sep); ok && s != "" {
				return s
			}
		}
	}
	return n
}

func mainName(wts []Worktree) string {
	for _, w := range wts {
		if w.Main {
			return w.Name()
		}
	}
	return ""
}

var worktreeArgs = []string{"worktree", "list", "--porcelain"}

func parseWorktrees(out string) []Worktree {
	var wts []Worktree
	var cur *Worktree
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		key, val, _ := strings.Cut(line, " ")
		switch key {
		case "worktree":
			wts = append(wts, Worktree{Path: val, Dirty: -1, Main: len(wts) == 0})
			cur = &wts[len(wts)-1]
		case "HEAD":
			if cur != nil {
				cur.Head = val
			}
		case "branch":
			if cur != nil {
				cur.Branch = strings.TrimPrefix(val, "refs/heads/")
			}
		case "detached":
			if cur != nil {
				cur.Detached = true
			}
		case "bare":
			if cur != nil {
				cur.Bare = true
			}
		case "locked":
			if cur != nil {
				cur.Locked = true
			}
		case "prunable":
			if cur != nil {
				cur.Prunable = true
			}
		case "":
			cur = nil
		}
	}
	return wts
}

// dirtyCount counts changed and untracked files. --no-optional-locks stops
// status refreshing the index, so reading it writes nothing.
func dirtyCount(path string) int {
	out, err := git(path, 10*time.Second, "--no-optional-locks", "status", "--porcelain=v1")
	if err != nil {
		return -1
	}
	n := 0
	for _, l := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n
}

// worktreesAt maps a commit hash to the worktrees checked out on it.
func worktreesAt(wts []Worktree) map[string][]Worktree {
	m := map[string][]Worktree{}
	for _, w := range wts {
		if w.Head != "" && !w.Bare {
			m[w.Head] = append(m[w.Head], w)
		}
	}
	return m
}
