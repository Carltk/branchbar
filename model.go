package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Snapshot is everything the UI draws for the selected repo. It is replaced
// whole, never changed in place, so the UI can read it without a lock.
type Snapshot struct {
	Index     int
	Repo      Repo
	Slug      string // owner/repo PRs are read from
	Rows      []Row
	Lanes     int
	PRs       []PR
	Worktrees []Worktree
	Tracks    map[string]Track // local branch -> where it stands on the remote
	Unpushed  map[string]bool  // commits on no remote branch
	HasRemote bool             // any remote branch at all; without one nothing is marked
	GitErr    string
	PRErr     string
	FetchErr  string
	LoadedAt  time.Time
	FetchedAt time.Time
	PRsAt     time.Time
	PRsLoaded bool
}

// Model keeps the selected repo's snapshot current: the graph on any ref
// change, remotes and PRs on a poll.
type Model struct {
	cfg    Config
	repos  []Repo // guarded by mu; cfg.Repos is only the list at start
	snap   atomic.Pointer[Snapshot]
	notify func()

	mu  sync.Mutex
	gen int // bumps on every repo switch; stale results are dropped
	st  State

	switchCh chan int
	pollNow  chan struct{}
	// The generation (+1) whose fetch / PR read is in flight; 0 when none.
	// Per generation, so switching repo mid-poll still polls the new one.
	busyPR  atomic.Int64
	busyGit atomic.Int64
	cfgErr  string
}

func newModel(cfg Config, st State) *Model {
	m := &Model{cfg: cfg, st: st, repos: append([]Repo(nil), cfg.Repos...),
		switchCh: make(chan int, 1), pollNow: make(chan struct{}, 1), notify: func() {}}
	sel := 0
	if len(m.repos) == 0 {
		sel = -1
	}
	for i, r := range m.repos {
		if r.Name == st.Selected {
			sel = i
		}
	}
	s := &Snapshot{Index: sel}
	if sel >= 0 {
		s.Repo = m.repos[sel]
	}
	m.snap.Store(s)
	return m
}

func (m *Model) Snapshot() *Snapshot { return m.snap.Load() }

// ConfigError is why the config file could not be read, "" when it was.
func (m *Model) ConfigError() string { return m.cfgErr }

// Repos is a copy of the list, safe to hold while it changes.
func (m *Model) Repos() []Repo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Repo(nil), m.repos...)
}

// Select switches to repo i; -1 (only with an empty list) shows nothing.
func (m *Model) Select(i int) {
	select {
	case <-m.switchCh:
	default:
	}
	m.switchCh <- i
}

// AddRepo adds the repo containing dir (any folder inside a work tree) and
// switches to it. A repo already on the list is just selected.
func (m *Model) AddRepo(dir string) (string, error) {
	out, err := git(dir, 10*time.Second, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("%s is not inside a git repo", filepath.Base(dir))
	}
	top := filepath.ToSlash(filepath.Clean(strings.TrimSpace(string(out))))
	m.mu.Lock()
	for i, r := range m.repos {
		if samePath(r.Path, top) {
			m.mu.Unlock()
			m.Select(i)
			return r.Name, nil
		}
	}
	name := uniqueName(m.repos, filepath.Base(filepath.FromSlash(top)))
	m.repos = append(m.repos, Repo{Name: name, Path: top})
	i := len(m.repos) - 1
	err = m.saveLocked()
	m.mu.Unlock()
	m.Select(i)
	return name, err
}

// RemoveRepo takes repo i off the list (the repo itself is untouched) and
// keeps the selection on the same repo, or a neighbour if it was this one.
func (m *Model) RemoveRepo(i int) error {
	m.mu.Lock()
	if i < 0 || i >= len(m.repos) {
		m.mu.Unlock()
		return nil
	}
	m.repos = append(m.repos[:i:i], m.repos[i+1:]...)
	err := m.saveLocked()
	cur := m.snap.Load().Index
	n := len(m.repos)
	m.mu.Unlock()
	switch {
	case n == 0:
		cur = -1
	case cur == i:
		cur = min(i, n-1)
	case cur > i:
		cur--
	}
	m.Select(cur)
	return err
}

func (m *Model) saveLocked() error {
	if m.cfgErr != "" {
		// Saving now would replace the user's file, typo and all, with only
		// what we managed to read: nothing.
		return fmt.Errorf("config.json has an error; fix it first: %s", m.cfgErr)
	}
	c := m.cfg
	c.Repos = append([]Repo{}, m.repos...)
	if err := writeJSON(configPath(), c); err != nil {
		log.Printf("save config: %v", err)
		return err
	}
	return nil
}

// samePath compares by identity on disk first, so 8.3 short names, case and
// slashes do not make one folder look like two.
func samePath(a, b string) bool {
	if fa, err := os.Stat(a); err == nil {
		if fb, err := os.Stat(b); err == nil {
			return os.SameFile(fa, fb)
		}
	}
	a, b = filepath.Clean(filepath.FromSlash(a)), filepath.Clean(filepath.FromSlash(b))
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func uniqueName(repos []Repo, base string) string {
	taken := map[string]bool{}
	for _, r := range repos {
		taken[r.Name] = true
	}
	name := base
	for n := 2; taken[name]; n++ {
		name = fmt.Sprintf("%s (%d)", base, n)
	}
	return name
}

// Poll asks for a fetch and PR read now, e.g. when the panel opens.
func (m *Model) Poll() {
	select {
	case m.pollNow <- struct{}{}:
	default:
	}
}

func (m *Model) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st
}

func (m *Model) SavePos(x, y int) {
	m.mu.Lock()
	m.st.X, m.st.Y, m.st.HasPos = x, y, true
	st := m.st
	m.mu.Unlock()
	if err := saveState(st); err != nil {
		log.Printf("save state: %v", err)
	}
}

// update applies f to a copy of the snapshot, unless the repo changed since
// the work behind f began.
func (m *Model) update(gen int, f func(*Snapshot)) {
	m.mu.Lock()
	if gen != m.gen {
		m.mu.Unlock()
		return
	}
	s := *m.snap.Load()
	f(&s)
	m.snap.Store(&s)
	m.mu.Unlock()
	m.notify()
}

func (m *Model) run() {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("watcher: %v (the graph refreshes on the poll only)", err)
	}
	var events <-chan fsnotify.Event
	var errs <-chan error
	if w != nil {
		events, errs = w.Events, w.Errors
		defer w.Close()
	}
	var watched []string
	poll := time.NewTicker(time.Duration(m.cfg.poll()) * time.Second)
	defer poll.Stop()
	var debounce <-chan time.Time

	sel := m.snap.Load().Index
	start := func(i int) {
		m.mu.Lock()
		m.gen++
		gen := m.gen
		if i < 0 || i >= len(m.repos) {
			m.snap.Store(&Snapshot{Index: -1})
			m.mu.Unlock()
			m.notify()
			if w != nil {
				for _, p := range watched {
					_ = w.Remove(p)
				}
				watched = nil
			}
			return
		}
		r := m.repos[i]
		log.Printf("select %d %s", i, r.Name)
		m.st.Selected = r.Name
		st := m.st
		m.snap.Store(&Snapshot{Index: i, Repo: r})
		m.mu.Unlock()
		m.notify()
		_ = saveState(st)

		if w != nil {
			for _, p := range watched {
				_ = w.Remove(p)
			}
			watched = watchDirs(r.Path)
			for _, p := range watched {
				if err := w.Add(p); err != nil {
					log.Printf("watch %s: %v", p, err)
				}
			}
		}
		m.loadGraph(gen)
		m.pollRemote(gen)
	}
	start(sel)

	for {
		select {
		case i := <-m.switchCh:
			sel = i
			start(i)
		case <-m.pollNow:
			if m.snap.Load().Index >= 0 {
				m.pollRemote(m.curGen())
			}
		case <-poll.C:
			if m.snap.Load().Index >= 0 {
				gen := m.curGen()
				// Re-read locally too: with fetch off, a failed watcher or a
				// reftable repo, nothing else would; it also refreshes the
				// worktrees' dirty counts.
				m.loadGraph(gen)
				m.pollRemote(gen)
			}
		case e, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if refEvent(e.Name) {
				debounce = time.After(300 * time.Millisecond)
			}
			if e.Op&fsnotify.Create != 0 && w != nil {
				// A new branch can create several directory levels at once
				// (refs/heads/a/b/c): watch every one of them, and reload,
				// since the ref file inside may already be written.
				if fi, err := os.Stat(e.Name); err == nil && fi.IsDir() {
					_ = filepath.WalkDir(e.Name, func(p string, d os.DirEntry, err error) error {
						if err == nil && d.IsDir() {
							_ = w.Add(p)
							watched = append(watched, p)
						}
						return nil
					})
					debounce = time.After(300 * time.Millisecond)
				}
			}
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			log.Printf("watch error: %v", err)
		case <-debounce:
			debounce = nil
			if m.snap.Load().Index >= 0 {
				m.loadGraph(m.curGen())
			}
		}
	}
}

func (m *Model) curGen() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gen
}

// refEvent is true for files that move a branch, tag or HEAD. The index and
// objects change all the time (an editor's git status) and are ignored.
func refEvent(name string) bool {
	n := filepath.ToSlash(name)
	base := filepath.Base(name)
	if strings.HasSuffix(base, ".lock") {
		return false
	}
	// HEAD covers every linked worktree's admin dir (worktrees/<name>/HEAD);
	// their index files churn with every git status and must not count.
	return base == "HEAD" || base == "packed-refs" || strings.Contains(n, "/refs/")
}

// watchDirs are the git dirs holding HEADs and refs: the common dir, its
// refs tree and each linked worktree's admin dir.
func watchDirs(repo string) []string {
	out, err := git(repo, 5*time.Second, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil
	}
	common := strings.TrimSpace(string(out))
	dirs := []string{common}
	for _, top := range []string{"refs", "worktrees"} {
		_ = filepath.WalkDir(filepath.Join(common, top), func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				dirs = append(dirs, p)
			}
			return nil
		})
	}
	return dirs
}

// loadGraph re-reads history and worktrees. Local only: fast and offline.
func (m *Model) loadGraph(gen int) {
	if gen != m.curGen() {
		return // the repo changed; this work would only be thrown away
	}
	s := m.snap.Load()
	r := s.Repo
	out, err := git(r.Path, 20*time.Second, logArgs(m.cfg.commits())...)
	var rows []Row
	lanes := 0
	if err == nil {
		var cs []Commit
		if cs, err = parseLog(string(out)); err == nil {
			rows, lanes = Layout(cs)
		}
	}
	tracks, hasRemote := readTracking(r.Path)
	var unpushed map[string]bool
	if hasRemote {
		unpushed = readUnpushed(r.Path, m.cfg.commits())
	}
	var wts []Worktree
	if wo, werr := git(r.Path, 10*time.Second, worktreeArgs...); werr == nil {
		wts = parseWorktrees(string(wo))
	}
	slug := s.Slug
	if slug == "" {
		slug = r.GitHub
		if slug == "" {
			if u, uerr := git(r.Path, 5*time.Second, "remote", "get-url", "origin"); uerr == nil {
				slug = githubSlug(string(u))
			}
		}
	}
	log.Printf("graph %s: %d rows, %d worktrees, err=%v", r.Name, len(rows), len(wts), err)
	m.update(gen, func(s *Snapshot) {
		if err != nil {
			s.GitErr = err.Error()
			return
		}
		s.GitErr = ""
		s.Rows, s.Lanes, s.Slug, s.LoadedAt = rows, lanes, slug, time.Now()
		s.Tracks, s.Unpushed, s.HasRemote = tracks, unpushed, hasRemote
		// Keep dirty counts already read until the next remote poll.
		old := map[string]int{}
		for _, w := range s.Worktrees {
			old[w.Path] = w.Dirty
		}
		for i := range wts {
			if d, ok := old[wts[i].Path]; ok {
				wts[i].Dirty = d
			}
		}
		s.Worktrees = wts
	})
	go m.readDirty(gen, wts)
	// A reload churns through a few MB of git output; hand it back rather
	// than let an idle chip sit on the peak.
	debug.FreeOSMemory()
}

func (m *Model) readDirty(gen int, wts []Worktree) {
	got := map[string]int{}
	for _, w := range wts {
		if !w.Bare && !w.Prunable {
			got[w.Path] = dirtyCount(w.Path)
		}
	}
	m.update(gen, func(s *Snapshot) {
		ws := append([]Worktree(nil), s.Worktrees...)
		for i := range ws {
			if d, ok := got[ws[i].Path]; ok {
				ws[i].Dirty = d
			}
		}
		s.Worktrees = ws
	})
}

// pollRemote fetches and re-reads PRs in the background; a poll still
// running is not started twice.
func (m *Model) pollRemote(gen int) {
	s := m.snap.Load()
	r := s.Repo
	tag := int64(gen) + 1
	if m.cfg.fetch() && m.busyGit.Swap(tag) != tag {
		go func() {
			defer m.busyGit.CompareAndSwap(tag, 0)
			_, err := git(r.Path, 60*time.Second, "fetch", "--all", "--prune", "--quiet", "--no-write-fetch-head", "--no-recurse-submodules")
			m.update(gen, func(s *Snapshot) {
				s.FetchErr = ""
				if err != nil {
					s.FetchErr = err.Error()
				} else {
					s.FetchedAt = time.Now()
				}
			})
			m.loadGraph(gen)
		}()
	}
	if m.busyPR.Swap(tag) != tag {
		go func() {
			defer m.busyPR.CompareAndSwap(tag, 0)
			slug := r.GitHub
			if slug == "" {
				slug = m.snap.Load().Slug
			}
			if slug == "" {
				if u, err := git(r.Path, 5*time.Second, "remote", "get-url", "origin"); err == nil {
					slug = githubSlug(string(u))
				}
			}
			if slug == "" {
				m.update(gen, func(s *Snapshot) { s.PRErr = "no GitHub remote" })
				return
			}
			prs, err := fetchPRsFor(r, slug)
			log.Printf("prs %s (%s): %d open, err=%v", r.Name, slug, len(prs), err)
			m.update(gen, func(s *Snapshot) {
				s.Slug = slug
				if err != nil {
					s.PRErr = err.Error()
					return
				}
				s.PRErr, s.PRs, s.PRsAt, s.PRsLoaded = "", prs, time.Now(), true
			})
		}()
	}
}
