package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// gitRepo makes a repo with n commits in a temp dir and returns its path.
func gitRepo(t *testing.T, name string, n int) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	g := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	g("init", "-q", "-b", "main")
	for i := 0; i < n; i++ {
		if err := os.WriteFile(filepath.Join(dir, "sub", "f"), []byte{byte('a' + i)}, 0o644); err != nil {
			t.Fatal(err)
		}
		g("add", "-A")
		g("commit", "-qm", "c")
	}
	return dir
}

func savedRepos(t *testing.T) []Repo {
	t.Helper()
	b, err := os.ReadFile(configPath())
	if err != nil {
		t.Fatal(err)
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c.Repos
}

func TestAddRemoveRepo(t *testing.T) {
	t.Setenv("BRANCHBAR_DIR", t.TempDir())
	a, b := gitRepo(t, "alpha", 1), gitRepo(t, "beta", 1)
	m := newModel(Config{PollSeconds: 60}, State{})

	// A folder inside the work tree adds the repo at its top level.
	name, err := m.AddRepo(filepath.Join(a, "sub"))
	if err != nil || name != "alpha" {
		t.Fatalf("add alpha: %q %v", name, err)
	}
	if got := <-m.switchCh; got != 0 {
		t.Fatalf("selected %d after first add", got)
	}
	if _, err := m.AddRepo(b); err != nil {
		t.Fatal(err)
	}
	<-m.switchCh
	// Adding it again selects it rather than listing it twice.
	if _, err := m.AddRepo(a); err != nil {
		t.Fatal(err)
	}
	if got := <-m.switchCh; got != 0 || len(m.Repos()) != 2 {
		t.Fatalf("re-add: selected %d, %d repos", got, len(m.Repos()))
	}
	if rs := savedRepos(t); len(rs) != 2 || rs[0].Name != "alpha" || rs[1].Name != "beta" || !samePath(rs[0].Path, a) {
		t.Fatalf("saved %+v", rs)
	}

	// Not a repo.
	if _, err := m.AddRepo(t.TempDir()); err == nil || !strings.Contains(err.Error(), "not inside a git repo") {
		t.Fatalf("plain folder: %v", err)
	}

	// Removing the selected repo moves to a neighbour; removing the last
	// leaves nothing selected.
	m.snap.Store(&Snapshot{Index: 1})
	if err := m.RemoveRepo(1); err != nil {
		t.Fatal(err)
	}
	if got := <-m.switchCh; got != 0 {
		t.Fatalf("after removing selected: %d", got)
	}
	m.snap.Store(&Snapshot{Index: 0})
	if err := m.RemoveRepo(0); err != nil {
		t.Fatal(err)
	}
	if got := <-m.switchCh; got != -1 {
		t.Fatalf("after removing last: %d", got)
	}
	if rs := savedRepos(t); len(rs) != 0 {
		t.Fatalf("saved %+v", rs)
	}
}

func TestRemoveKeepsSelectionOnSameRepo(t *testing.T) {
	t.Setenv("BRANCHBAR_DIR", t.TempDir())
	m := newModel(Config{Repos: []Repo{{Name: "a"}, {Name: "b"}, {Name: "c"}}}, State{Selected: "c"})
	if m.Snapshot().Index != 2 {
		t.Fatalf("start index %d", m.Snapshot().Index)
	}
	if err := m.RemoveRepo(0); err != nil {
		t.Fatal(err)
	}
	if got := <-m.switchCh; got != 1 || m.Repos()[got].Name != "c" {
		t.Fatalf("selection moved to %d", got)
	}
}

func TestBrokenConfigIsNeverOverwritten(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BRANCHBAR_DIR", dir)
	broken := []byte(`{"repos":[{"name":"x","path":"D:\Src"}]}`)
	if err := os.WriteFile(configPath(), broken, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig()
	if err == nil {
		t.Fatal("bad escape parsed")
	}
	m := newModel(cfg, State{})
	m.cfgErr = err.Error()
	if _, err := m.AddRepo(gitRepo(t, "r", 1)); err == nil {
		t.Fatal("add saved over a broken config")
	}
	if b, _ := os.ReadFile(configPath()); string(b) != string(broken) {
		t.Fatalf("config changed: %s", b)
	}
}

// log.showSignature=true in the user's config must not leak signature text
// into the hashes.
func TestLogIgnoresShowSignature(t *testing.T) {
	dir := gitRepo(t, "sig", 3)
	if out, err := exec.Command("git", "-C", dir, "config", "log.showSignature", "true").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	out, err := git(dir, 10*time.Second, logArgs(10)...)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := parseLog(string(out))
	if err != nil || len(cs) != 3 {
		t.Fatalf("%d commits, %v", len(cs), err)
	}
	hex := regexp.MustCompile(`^[0-9a-f]{40}$`)
	for _, c := range cs {
		if !hex.MatchString(c.Hash) {
			t.Fatalf("hash %q", c.Hash)
		}
	}
	if _, w := Layout(cs); w != 1 {
		t.Fatalf("linear history laid out %d lanes wide", w)
	}
}

func TestRefEventIgnoresIndexChurn(t *testing.T) {
	for name, want := range map[string]bool{
		`D:\r\.git\worktrees\alerts\index`: false,
		`D:\r\.git\worktrees\alerts\HEAD`:  true,
		`D:\r\.git\index`:                  false,
		`D:\worktrees\app\.git\index`:      false,
		`D:\r\.git\refs\heads\main`:        true,
		`D:\r\.git\refs\heads\main.lock`:   false,
		`D:\r\.git\packed-refs`:            true,
	} {
		if got := refEvent(filepath.FromSlash(strings.ReplaceAll(name, `\`, "/"))); got != want {
			t.Errorf("%s: %v want %v", name, got, want)
		}
	}
}
