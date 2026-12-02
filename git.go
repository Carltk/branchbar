package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// RefKind says what a decoration on a commit is.
type RefKind int

const (
	RefLocal    RefKind = iota // refs/heads/x
	RefHead                    // refs/heads/x and HEAD points at it
	RefRemote                  // refs/remotes/<remote>/x
	RefTag                     // refs/tags/x
	RefDetached                // HEAD with no branch
)

type Ref struct {
	Name string // short: "main", "origin/main", "v1.2"
	Kind RefKind
}

// Branch is the branch part of a remote ref ("origin/feat/x" -> "feat/x").
func (r Ref) Branch() string {
	if r.Kind != RefRemote {
		return r.Name
	}
	if i := strings.IndexByte(r.Name, '/'); i >= 0 {
		return r.Name[i+1:]
	}
	return r.Name
}

type Commit struct {
	Hash    string
	Parents []string
	Refs    []Ref
	Subject string
	Author  string
	Time    time.Time
}

const (
	fieldSep  = "\x1f"
	recordSep = "\x1e"
)

// logArgs reads the newest n commits on every ref but the stash, children
// before parents, with full ref names so a local "feat/x" is never mistaken
// for a remote one.
//
// log.showSignature in the user's config would print signature text before
// each record, so it is forced off. Notes, prefetch, replace, bisect and
// filter-branch backups are history git keeps beside the branches; they are
// left out rather than drawn as unlabelled rows.
func logArgs(n int) []string {
	return []string{"-c", "log.showSignature=false", "log",
		"--exclude=refs/stash", "--exclude=refs/notes/*", "--exclude=refs/prefetch/*",
		"--exclude=refs/original/*", "--exclude=refs/bisect/*", "--exclude=refs/replace/*",
		"--all", "--topo-order", "--decorate=full",
		"-n", strconv.Itoa(n), "--format=%H%x1f%P%x1f%D%x1f%s%x1f%an%x1f%ct%x1e"}
}

func parseLog(out string) ([]Commit, error) {
	var cs []Commit
	for _, rec := range strings.Split(out, recordSep) {
		rec = strings.TrimLeft(rec, "\r\n")
		if rec == "" {
			continue
		}
		f := strings.Split(rec, fieldSep)
		if len(f) != 6 {
			return nil, fmt.Errorf("git log record has %d fields, want 6", len(f))
		}
		c := Commit{Hash: f[0], Refs: parseRefs(f[2]), Subject: f[3], Author: f[4]}
		if f[1] != "" {
			c.Parents = strings.Fields(f[1])
		}
		if sec, err := strconv.ParseInt(strings.TrimSpace(f[5]), 10, 64); err == nil {
			c.Time = time.Unix(sec, 0)
		}
		cs = append(cs, c)
	}
	return cs, nil
}

// parseRefs reads a --decorate=full %D string, e.g.
// "HEAD -> refs/heads/main, refs/remotes/origin/main, tag: refs/tags/v1".
// <remote>/HEAD is dropped: it only repeats the default branch.
func parseRefs(d string) []Ref {
	var refs []Ref
	for _, p := range strings.Split(d, ", ") {
		p = strings.TrimSpace(p)
		switch {
		case p == "":
		case p == "HEAD":
			refs = append(refs, Ref{Name: "HEAD", Kind: RefDetached})
		case strings.HasPrefix(p, "HEAD -> "):
			refs = append(refs, Ref{Name: strings.TrimPrefix(strings.TrimPrefix(p, "HEAD -> "), "refs/heads/"), Kind: RefHead})
		case strings.HasPrefix(p, "tag: "):
			refs = append(refs, Ref{Name: strings.TrimPrefix(strings.TrimPrefix(p, "tag: "), "refs/tags/"), Kind: RefTag})
		case strings.HasPrefix(p, "refs/heads/"):
			refs = append(refs, Ref{Name: strings.TrimPrefix(p, "refs/heads/"), Kind: RefLocal})
		case strings.HasPrefix(p, "refs/remotes/"):
			name := strings.TrimPrefix(p, "refs/remotes/")
			if _, rest, _ := strings.Cut(name, "/"); rest == "HEAD" {
				continue
			}
			refs = append(refs, Ref{Name: name, Kind: RefRemote})
		case strings.HasPrefix(p, "refs/tags/"):
			refs = append(refs, Ref{Name: strings.TrimPrefix(p, "refs/tags/"), Kind: RefTag})
		}
	}
	return refs
}

// shownRefs drops a remote ref that sits on the same commit as the local
// branch of the same name: in sync, so it says nothing new.
func shownRefs(refs []Ref) []Ref {
	local := map[string]bool{}
	for _, r := range refs {
		if r.Kind == RefLocal || r.Kind == RefHead {
			local[r.Name] = true
		}
	}
	out := make([]Ref, 0, len(refs))
	for _, r := range refs {
		if r.Kind == RefRemote && local[r.Branch()] {
			continue
		}
		out = append(out, r)
	}
	return out
}

var githubURL = regexp.MustCompile(`(?:^|[@/])github\.com(?::\d+)?[:/]([^/\s]+)/([^/\s]+?)(?:\.git)?/?$`)

// githubSlug turns a remote URL into "owner/repo", or "" if it is not GitHub.
func githubSlug(url string) string {
	m := githubURL.FindStringSubmatch(strings.TrimSpace(url))
	if m == nil {
		return ""
	}
	return m[1] + "/" + m[2]
}

// age is a short relative time: "now", "5m", "3h", "2d", "3w", "4mo", "2y".
func age(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case t.IsZero():
		return ""
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 14*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%dw", int(d.Hours()/24/7))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo", int(d.Hours()/24/30))
	default:
		return fmt.Sprintf("%dy", int(d.Hours()/24/365))
	}
}
