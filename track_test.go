package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseTracking(t *testing.T) {
	out := "refs/heads/main\x1forigin/main\x1f\n" +
		"refs/heads/feat\x1forigin/feat\x1fahead 2, behind 1\n" +
		"refs/heads/wip\x1f\x1f\n" +
		"refs/heads/old\x1forigin/old\x1fgone\n" +
		"refs/remotes/origin/HEAD\x1f\x1f\n" +
		"refs/remotes/origin/main\x1f\x1f\n" +
		"refs/remotes/fork/main\x1f\x1f\n" +
		"refs/remotes/fork/side\x1f\x1f\r\n"
	tracks, remotes := parseTracking(out)
	want := map[string]Track{
		"main": {Upstream: "origin/main"},
		"feat": {Upstream: "origin/feat", Ahead: 2, Behind: 1},
		"wip":  {},
		"old":  {Gone: true},
	}
	if !reflect.DeepEqual(tracks, want) {
		t.Errorf("tracks = %+v, want %+v", tracks, want)
	}
	wantR := map[string]string{"main": "origin/main", "side": "fork/side"}
	if !reflect.DeepEqual(remotes, wantR) {
		t.Errorf("remotes = %v, want %v", remotes, wantR)
	}
}

func TestTrackLabel(t *testing.T) {
	for _, c := range []struct {
		t    Track
		want string
	}{
		{Track{Upstream: "origin/main"}, ""},
		{Track{Upstream: "origin/a", Ahead: 3}, "↑3"},
		{Track{Upstream: "origin/a", Behind: 1}, "↓1"},
		{Track{Upstream: "origin/a", Ahead: 2, Behind: 4}, "↑2 ↓4"},
		{Track{}, "local"},
		{Track{Gone: true}, "gone"},
	} {
		if got := c.t.Label(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.t, got, c.want)
		}
	}
}

// TestTrackingRealRepo builds a clone of a bare remote and checks every
// state against what git itself reports.
func TestTrackingRealRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	remote, work := filepath.Join(dir, "remote.git"), filepath.Join(dir, "work")
	g := func(in string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = in
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	commit := func(msg string) { g(work, "commit", "--allow-empty", "-q", "-m", msg) }
	g(dir, "init", "-q", "--bare", "-b", "main", remote)
	g(dir, "init", "-q", "-b", "main", work)
	g(work, "remote", "add", "origin", remote)
	commit("base")
	g(work, "push", "-q", "-u", "origin", "main")

	// main: one commit ahead of origin.
	commit("main ahead")
	// synced: pushed with -u, nothing new.
	g(work, "branch", "synced")
	g(work, "push", "-q", "-u", "origin", "synced")
	// noU: pushed without -u, then one more local commit.
	g(work, "switch", "-q", "-c", "noU")
	g(work, "push", "-q", "origin", "noU")
	commit("noU ahead")
	// wip: never pushed.
	g(work, "switch", "-q", "-c", "wip")
	commit("wip 1")
	// old: pushed with -u, then deleted on the remote.
	g(work, "switch", "-q", "-c", "old", "main~1")
	g(work, "push", "-q", "-u", "origin", "old")
	g(work, "push", "-q", "origin", "--delete", "old")
	g(work, "switch", "-q", "main")

	tracks, has := readTracking(work)
	if !has {
		t.Fatal("hasRemote false")
	}
	want := map[string]string{"main": "↑1", "synced": "", "noU": "↑1", "wip": "local", "old": "gone"}
	for b, w := range want {
		if got := tracks[b].Label(); got != w {
			t.Errorf("%s: %q, want %q (%+v)", b, got, w, tracks[b])
		}
	}
	if tracks["noU"].Upstream != "origin/noU" {
		t.Errorf("noU upstream %q, want origin/noU", tracks["noU"].Upstream)
	}

	// main's extra commit is not here: origin/noU carries it, so it is on
	// the remote even though main's own upstream lacks it (main still ↑1).
	un := readUnpushed(work, 100)
	wantUn := map[string]bool{}
	for _, ref := range []string{"noU", "wip"} {
		wantUn[g(work, "rev-parse", ref)[:40]] = true
	}
	if !reflect.DeepEqual(un, wantUn) {
		t.Errorf("unpushed = %v, want %v", un, wantUn)
	}

	// Behind: someone else pushes to main from another clone.
	other := filepath.Join(dir, "other")
	g(dir, "clone", "-q", remote, other)
	g(other, "commit", "--allow-empty", "-q", "-m", "theirs")
	g(other, "push", "-q", "origin", "main")
	g(work, "fetch", "-q", "origin")
	tracks, _ = readTracking(work)
	if got := tracks["main"].Label(); got != "↑1 ↓1" {
		t.Errorf("main after their push: %q, want ↑1 ↓1", got)
	}
}
