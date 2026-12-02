package main

import (
	"reflect"
	"testing"
	"time"
)

func c(hash string, parents ...string) Commit { return Commit{Hash: hash, Parents: parents} }

func cols(rows []Row) []int {
	var out []int
	for _, r := range rows {
		out = append(out, r.Col)
	}
	return out
}

func hasSeg(r Row, s Seg) bool {
	for _, x := range r.Segs {
		if x.From == s.From && x.To == s.To && x.Y0 == s.Y0 && x.Y1 == s.Y1 {
			return true
		}
	}
	return false
}

func TestLanesLinear(t *testing.T) {
	rows, w := Layout([]Commit{c("c", "b"), c("b", "a"), c("a")})
	if !reflect.DeepEqual(cols(rows), []int{0, 0, 0}) || w != 1 {
		t.Fatalf("cols %v width %d", cols(rows), w)
	}
	if !hasSeg(rows[1], Seg{0, 0, Top, Mid, 0}) || !hasSeg(rows[1], Seg{0, 0, Mid, Bot, 0}) {
		t.Fatalf("middle row segs %+v", rows[1].Segs)
	}
	if len(rows[2].Segs) != 1 { // root: line in, nothing out
		t.Fatalf("root segs %+v", rows[2].Segs)
	}
}

// main: m2 merges feature (f1) into m1; f1 forked from base.
//
//	m2 (merge m1 f1)
//	f1 (base)
//	m1 (base)
//	base
func TestLanesMerge(t *testing.T) {
	rows, w := Layout([]Commit{c("m2", "m1", "f1"), c("f1", "base"), c("m1", "base"), c("base")})
	if got := cols(rows); !reflect.DeepEqual(got, []int{0, 1, 0, 0}) {
		t.Fatalf("cols %v", got)
	}
	if w != 2 {
		t.Fatalf("width %d", w)
	}
	if !hasSeg(rows[0], Seg{0, 1, Mid, Bot, 0}) {
		t.Fatalf("merge line missing: %+v", rows[0].Segs)
	}
	// f1's row: main passes straight through lane 0.
	if !hasSeg(rows[1], Seg{0, 0, Top, Bot, 0}) {
		t.Fatalf("pass-through missing: %+v", rows[1].Segs)
	}
	// base: both lanes converge on it.
	if !hasSeg(rows[3], Seg{1, 0, Top, Mid, 0}) || !hasSeg(rows[3], Seg{0, 0, Top, Mid, 0}) {
		t.Fatalf("converge missing: %+v", rows[3].Segs)
	}
}

// Two branch tips off one commit: the second tip starts a new lane, and the
// lanes converge on the shared parent.
func TestLanesTwoTips(t *testing.T) {
	rows, _ := Layout([]Commit{c("a", "p"), c("b", "p"), c("p")})
	if got := cols(rows); !reflect.DeepEqual(got, []int{0, 1, 0}) {
		t.Fatalf("cols %v", got)
	}
	if rows[0].Color == rows[1].Color {
		t.Fatal("two tips share a colour")
	}
	if !hasSeg(rows[2], Seg{1, 0, Top, Mid, 0}) {
		t.Fatalf("converge missing: %+v", rows[2].Segs)
	}
}

// A merge whose second parent is already awaited joins that lane rather than
// opening a new one.
func TestLanesMergeIntoExistingLane(t *testing.T) {
	rows, w := Layout([]Commit{c("x", "f"), c("m", "a", "f"), c("f", "a"), c("a")})
	if w != 2 {
		t.Fatalf("width %d, want 2: %v", w, cols(rows))
	}
	if !hasSeg(rows[1], Seg{rows[1].Col, 0, Mid, Bot, 0}) {
		t.Fatalf("merge into lane 0 missing: col %d %+v", rows[1].Col, rows[1].Segs)
	}
}

// Parents outside the window keep their lane to the bottom edge.
func TestLanesTruncated(t *testing.T) {
	rows, _ := Layout([]Commit{c("b", "a")})
	if !hasSeg(rows[0], Seg{0, 0, Mid, Bot, 0}) {
		t.Fatalf("line off the bottom missing: %+v", rows[0].Segs)
	}
}

func TestParseRefs(t *testing.T) {
	got := parseRefs("HEAD -> refs/heads/main, refs/remotes/origin/main, refs/remotes/origin/HEAD, tag: refs/tags/v1.2, refs/heads/feat/x, refs/remotes/origin/feat/x")
	want := []Ref{{"main", RefHead}, {"origin/main", RefRemote}, {"v1.2", RefTag}, {"feat/x", RefLocal}, {"origin/feat/x", RefRemote}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if got[4].Branch() != "feat/x" {
		t.Fatalf("branch %q", got[4].Branch())
	}
	if s := shownRefs(got); len(s) != 3 {
		t.Fatalf("in-sync remotes not hidden: %+v", s)
	}
	if r := parseRefs("refs/remotes/origin/HEAD, refs/remotes/origin/feat/HEAD"); len(r) != 1 || r[0].Name != "origin/feat/HEAD" {
		t.Fatalf("remote HEAD handling: %+v", r)
	}
	if d := parseRefs("HEAD"); len(d) != 1 || d[0].Kind != RefDetached {
		t.Fatalf("detached %+v", d)
	}
}

func TestParseLog(t *testing.T) {
	out := "aaa\x1fbbb ccc\x1fHEAD -> refs/heads/main\x1fMerge it\x1fAnn\x1f1700000000\x1e\n" +
		"bbb\x1f\x1f\x1fRoot\x1fAnn\x1f1690000000\x1e\n"
	cs, err := parseLog(out)
	if err != nil || len(cs) != 2 {
		t.Fatalf("%v %d", err, len(cs))
	}
	if !reflect.DeepEqual(cs[0].Parents, []string{"bbb", "ccc"}) || cs[0].Subject != "Merge it" || cs[0].Time.Unix() != 1700000000 {
		t.Fatalf("%+v", cs[0])
	}
	if cs[1].Parents != nil || len(cs[1].Refs) != 0 {
		t.Fatalf("%+v", cs[1])
	}
}

func TestGitHubSlug(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:ann/repo.git":              "ann/repo",
		"https://user@github.com/org/Some-App.git": "org/Some-App",
		"https://github.com/org/app":               "org/app",
		"ssh://git@github.com/org/app.git":         "org/app",
		"https://gitlab.com/org/app.git":           "",
		"https://github.com/org/app.git/":          "org/app",
		"https://mygithub.com/org/app.git":         "",
		"ssh://git@github.com:22/org/app.git":      "org/app",
	} {
		if got := githubSlug(in); got != want {
			t.Errorf("%s: got %q want %q", in, got, want)
		}
	}
}

func TestPRStatus(t *testing.T) {
	prs, err := parsePRs([]byte(`[
	 {"number":1,"headRefName":"a","statusCheckRollup":[{"__typename":"CheckRun","status":"COMPLETED","conclusion":"SUCCESS"}],"reviewDecision":"APPROVED"},
	 {"number":2,"headRefName":"b","statusCheckRollup":[{"__typename":"CheckRun","status":"IN_PROGRESS","conclusion":""}]},
	 {"number":3,"headRefName":"c","statusCheckRollup":[{"__typename":"CheckRun","status":"COMPLETED","conclusion":"SUCCESS"},{"__typename":"StatusContext","state":"FAILURE"}]},
	 {"number":4,"headRefName":"d","statusCheckRollup":[],"isCrossRepository":true}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	want := []CI{CIPass, CIPending, CIFail, CINone}
	for i, p := range prs {
		if p.CI() != want[i] {
			t.Errorf("#%d: CI %v want %v", p.Number, p.CI(), want[i])
		}
	}
	if prs[0].Review() != "approved" {
		t.Errorf("review %q", prs[0].Review())
	}
	by := prsByBranch(prs)
	if _, ok := by["d"]; ok {
		t.Error("fork PR got a branch badge")
	}
	got := rowPRs([]Ref{{"a", RefLocal}, {"origin/a", RefRemote}, {"origin/b", RefRemote}}, by)
	if len(got) != 2 || got[0].Number != 1 || got[1].Number != 2 {
		t.Fatalf("row PRs %+v", got)
	}
}

func TestParseWorktrees(t *testing.T) {
	out := "worktree D:/src/app\nHEAD aaa\nbranch refs/heads/main\n\n" +
		"worktree D:/src/app-wt/fix\nHEAD bbb\nbranch refs/heads/fix/login\nlocked\n\n" +
		"worktree D:/src/app-wt/probe\nHEAD aaa\ndetached\nprunable gitdir file points to non-existent location\n\n"
	wts := parseWorktrees(out)
	if len(wts) != 3 {
		t.Fatalf("%d worktrees", len(wts))
	}
	if !wts[0].Main || wts[1].Main || wts[0].Branch != "main" || wts[0].Dirty != -1 {
		t.Fatalf("%+v", wts[0])
	}
	if wts[1].Branch != "fix/login" || !wts[1].Locked || wts[1].Name() != "fix" {
		t.Fatalf("%+v", wts[1])
	}
	if !wts[2].Detached || !wts[2].Prunable || wts[2].Branch != "" {
		t.Fatalf("%+v", wts[2])
	}
	if at := worktreesAt(wts); len(at["aaa"]) != 2 || len(at["bbb"]) != 1 {
		t.Fatalf("%+v", at)
	}
}

func TestAge(t *testing.T) {
	now := time.Unix(1_000_000_000, 0)
	for d, want := range map[time.Duration]string{
		30 * time.Second: "now", 5 * time.Minute: "5m", 3 * time.Hour: "3h",
		2 * 24 * time.Hour: "2d", 21 * 24 * time.Hour: "3w", 120 * 24 * time.Hour: "4mo", 800 * 24 * time.Hour: "2y",
	} {
		if got := age(now.Add(-d), now); got != want {
			t.Errorf("%v: %q want %q", d, got, want)
		}
	}
}

func TestWorktreeShortName(t *testing.T) {
	main := Worktree{Path: "D:/src/app", Main: true}
	for path, want := range map[string]string{
		"D:/src/app-alerts": "alerts",
		"D:/src/app_x":      "x",
		"D:/src/Other":      "Other",
		"D:/src/app-":       "app-",
	} {
		if got := (Worktree{Path: path}).ShortName(main.Name()); got != want {
			t.Errorf("%s: %q want %q", path, got, want)
		}
	}
	if got := main.ShortName("app"); got != "app" {
		t.Errorf("main: %q", got)
	}
}

func TestCredentialPassword(t *testing.T) {
	out := "protocol=https\r\nhost=github.com\r\nusername=x-access-token\r\npassword=ghs_abc=def\r\n"
	if got := credentialPassword(out); got != "ghs_abc=def" {
		t.Fatalf("got %q", got)
	}
	if got := credentialPassword("protocol=https\nhost=github.com\n"); got != "" {
		t.Fatalf("no password line: got %q", got)
	}
}
