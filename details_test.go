package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func cardText(c *card) string {
	var b strings.Builder
	b.WriteString(c.Title + "\n")
	for _, l := range c.Lines {
		b.WriteString(l.Key + ": " + l.Val + "\n")
	}
	return b.String()
}

func wantAll(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}

func TestPRCard(t *testing.T) {
	var prs []PR
	err := json.Unmarshal([]byte(`[{"number":7,"title":"Add export","url":"https://github.com/o/r/pull/7",
		"headRefName":"feat/x","baseRefName":"main","isDraft":true,"reviewDecision":"CHANGES_REQUESTED",
		"author":{"login":"ann"},"additions":12,"deletions":3,"changedFiles":2,
		"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-03T00:00:00Z","labels":[{"name":"ui"}],
		"statusCheckRollup":[{"__typename":"CheckRun","name":"build","status":"COMPLETED","conclusion":"FAILURE"},
		{"__typename":"StatusContext","context":"ci/lint","state":"SUCCESS"}]}]`), &prs)
	if err != nil {
		t.Fatal(err)
	}
	s := &Snapshot{HasRemote: true, Tracks: map[string]Track{"feat/x": {Upstream: "origin/feat/x", Ahead: 2}}}
	got := cardText(prCard(prs[0], s, time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)))
	wantAll(t, got, "PR #7  Add export", "Author: ann", "feat/x  →  main", "State: draft",
		"Review: changes requested", "Checks: failing", ": build: failure", ": ci/lint: passed",
		"2 files  +12 −3", "Labels: ui", "2 commits not pushed (vs origin/feat/x)", "Updated:")
}

func TestTreeCard(t *testing.T) {
	s := &Snapshot{HasRemote: true, Tracks: map[string]Track{"wip": {}},
		Rows: []Row{{Commit: Commit{Hash: "abcdef1234", Subject: "Half done", Author: "ben"}}}}
	w := Worktree{Path: "D:/src/app-wip", Head: "abcdef1234", Branch: "wip", Dirty: 3, Locked: true}
	got := cardText(treeCard(w, s, time.Now()))
	wantAll(t, got, "Worktree  app-wip", "Path: D:/src/app-wip", "Branch: wip",
		"only on this machine, never pushed", "HEAD: abcdef1  Half done", "3 changed files", "Flags: locked")
}

func TestCommitCard(t *testing.T) {
	r := Row{Commit: Commit{Hash: "aaaaaaa111", Parents: []string{"bbbbbbb222", "ccccccc333"}, Subject: "Merge x",
		Author: "chen", Refs: []Ref{{"main", RefHead}, {"origin/main", RefRemote}, {"v2", RefTag}}}}
	s := &Snapshot{HasRemote: true, Unpushed: map[string]bool{"aaaaaaa111": true},
		Tracks: map[string]Track{"main": {Upstream: "origin/main", Ahead: 1, Behind: 2}}}
	by := map[string][]PR{"main": {{Number: 9, Title: "Release"}}}
	trees := map[string][]Worktree{"aaaaaaa111": {{Path: "D:/src/app", Dirty: 1}}}
	got := cardText(commitCard(r, s, by, trees, time.Now()))
	wantAll(t, got, "Commit: aaaaaaa111", "Parents: bbbbbbb, ccccccc  (merge)", "Pushed: no",
		"Branch: main  (checked out)", "1 commit not pushed, 2 commits to pull (vs origin/main)",
		"Remote: origin/main", "Tags: v2", "Worktree: D:/src/app  ·  1 changed", "PR: #9 Release")
}

func TestParseShow(t *testing.T) {
	body, stat := parseShow("Subject\n\nLine one\nLine two\n\x1e\n 2 files changed, 5 insertions(+)\n")
	if body != "Line one\nLine two" || stat != "2 files changed, 5 insertions(+)" {
		t.Errorf("body %q stat %q", body, stat)
	}
	body, stat = parseShow("Only a subject\n\x1e\n")
	if body != "" || stat != "" {
		t.Errorf("subject only: body %q stat %q", body, stat)
	}
}

// TestShowRealMerge: a merge commit's diffstat is against its first parent,
// and the body comes through.
func TestShowRealMerge(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	g := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g("init", "-q", "-b", "main")
	write("a.txt", "a\n")
	g("add", "-A")
	g("commit", "-q", "-m", "base")
	g("switch", "-q", "-c", "side")
	write("b.txt", "b1\nb2\n")
	g("add", "-A")
	g("commit", "-q", "-m", "side work")
	g("switch", "-q", "main")
	g("merge", "-q", "--no-ff", "side", "-m", "Merge side\n\nBrings in b.")
	out, err := git(dir, 10*time.Second, showArgs("HEAD")...)
	if err != nil {
		t.Fatal(err)
	}
	body, stat := parseShow(string(out))
	if body != "Brings in b." {
		t.Errorf("body %q", body)
	}
	if !strings.Contains(stat, "1 file changed, 2 insertions(+)") {
		t.Errorf("stat %q", stat)
	}
}
