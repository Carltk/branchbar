package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Track is where a local branch stands against the remote: how many commits
// it has that the remote lacks (Ahead) and the other way round (Behind).
type Track struct {
	Upstream string // "origin/main"; "" when the branch has never been pushed
	Ahead    int
	Behind   int
	Gone     bool // its upstream was deleted on the remote
}

// Local is true when the branch exists only on this machine.
func (t Track) Local() bool { return t.Upstream == "" && !t.Gone }

// Synced is true when the remote has exactly this branch: nothing to mark.
func (t Track) Synced() bool { return t.Upstream != "" && t.Ahead == 0 && t.Behind == 0 }

// Label is the short mark after a branch name: "↑2", "↓1", "↑2 ↓1",
// "local", "gone", or "" when in sync.
func (t Track) Label() string {
	switch {
	case t.Gone:
		return "gone"
	case t.Local():
		return "local"
	}
	var p []string
	if t.Ahead > 0 {
		p = append(p, fmt.Sprintf("↑%d", t.Ahead))
	}
	if t.Behind > 0 {
		p = append(p, fmt.Sprintf("↓%d", t.Behind))
	}
	return strings.Join(p, " ")
}

// trackArgs lists every local and remote-tracking branch with its configured
// upstream and git's own ahead/behind count against it.
var trackArgs = []string{"for-each-ref",
	"--format=%(refname)%1f%(upstream:short)%1f%(upstream:track,nobracket)",
	"refs/heads", "refs/remotes"}

// parseTracking reads trackArgs output. It returns each local branch's
// Track, plus the remote branches found, branch name -> "remote/branch"
// ("origin" preferred when several remotes carry the same name).
func parseTracking(out string) (map[string]Track, map[string]string) {
	tracks := map[string]Track{}
	remotes := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\x1f")
		if len(f) != 3 {
			continue
		}
		switch {
		case strings.HasPrefix(f[0], "refs/heads/"):
			name := strings.TrimPrefix(f[0], "refs/heads/")
			tracks[name] = parseTrack(f[1], f[2])
		case strings.HasPrefix(f[0], "refs/remotes/"):
			short := strings.TrimPrefix(f[0], "refs/remotes/")
			remote, branch, ok := strings.Cut(short, "/")
			if !ok || branch == "HEAD" {
				continue
			}
			if _, have := remotes[branch]; !have || remote == "origin" {
				remotes[branch] = short
			}
		}
	}
	return tracks, remotes
}

// parseTrack reads one %(upstream:track,nobracket): "ahead 2, behind 1",
// "gone", or "" (in sync, or no upstream at all).
func parseTrack(upstream, track string) Track {
	t := Track{Upstream: upstream}
	for _, p := range strings.Split(track, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), " ")
		n, _ := strconv.Atoi(v)
		switch k {
		case "ahead":
			t.Ahead = n
		case "behind":
			t.Behind = n
		case "gone":
			t.Gone = true
		}
	}
	if t.Gone {
		t.Upstream = ""
	}
	return t
}

// readTracking works out every local branch's Track. A branch pushed without
// -u has no upstream configured, but the remote has it under the same name:
// it is counted against that branch rather than called local.
func readTracking(repo string) (map[string]Track, bool) {
	out, err := git(repo, 10*time.Second, trackArgs...)
	if err != nil {
		return nil, false
	}
	tracks, remotes := parseTracking(string(out))
	for name, t := range tracks {
		if !t.Local() {
			continue
		}
		rb, ok := remotes[name]
		if !ok {
			continue
		}
		c, err := git(repo, 10*time.Second, "rev-list", "--left-right", "--count",
			"refs/heads/"+name+"...refs/remotes/"+rb)
		if err != nil {
			continue
		}
		f := strings.Fields(string(c))
		if len(f) != 2 {
			continue
		}
		t.Upstream = rb
		t.Ahead, _ = strconv.Atoi(f[0])
		t.Behind, _ = strconv.Atoi(f[1])
		tracks[name] = t
	}
	return tracks, len(remotes) > 0
}

// readUnpushed is the set of commits, among the newest n, that are on a
// local branch or HEAD but on no remote branch: work that exists only here.
func readUnpushed(repo string, n int) map[string]bool {
	out, err := git(repo, 20*time.Second, "rev-list", "-n", strconv.Itoa(n),
		"--branches", "HEAD", "--not", "--remotes")
	if err != nil {
		return nil
	}
	set := map[string]bool{}
	for _, h := range strings.Fields(string(out)) {
		set[h] = true
	}
	return set
}
