package main

import (
	"log"
	"os"
	"path/filepath"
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
	snap   atomic.Pointer[Snapshot]
	notify func()

	mu  sync.Mutex
	gen int // bumps on every repo switch; stale results are dropped
	st  State

	switchCh chan int
	pollNow  chan struct{}
	busyPR   atomic.Bool
	busyGit  atomic.Bool
}

func newModel(cfg Config, st State) *Model {
	m := &Model{cfg: cfg, st: st, switchCh: make(chan int, 1), pollNow: make(chan struct{}, 1), notify: func() {}}
	sel := 0
	for i, r := range cfg.Repos {
		if r.Name == st.Selected {
			sel = i
		}
	}
	s := &Snapshot{Index: sel}
	if sel < len(cfg.Repos) {
		s.Repo = cfg.Repos[sel]
	}
	m.snap.Store(s)
	return m
}

func (m *Model) Snapshot() *Snapshot { return m.snap.Load() }
func (m *Model) Repos() []Repo       { return m.cfg.Repos }

func (m *Model) Select(i int) {
	if i < 0 || i >= len(m.cfg.Repos) {
		return
	}
	select {
	case <-m.switchCh:
	default:
	}
	m.switchCh <- i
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
	if len(m.cfg.Repos) == 0 {
		return
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("watcher: %v (refs refresh on the poll only)", err)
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
		log.Printf("select %d %s", i, m.cfg.Repos[i].Name)
		m.mu.Lock()
		m.gen++
		gen := m.gen
		r := m.cfg.Repos[i]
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
			m.pollRemote(m.curGen())
		case <-poll.C:
			m.pollRemote(m.curGen())
		case e, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if refEvent(e.Name) {
				debounce = time.After(300 * time.Millisecond)
			}
			if e.Op&fsnotify.Create != 0 && w != nil {
				// New refs/heads/feat/ dirs need watching too.
				if fi, err := os.Stat(e.Name); err == nil && fi.IsDir() {
					_ = w.Add(e.Name)
					watched = append(watched, e.Name)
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
			m.loadGraph(m.curGen())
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
	return base == "HEAD" || base == "packed-refs" || strings.Contains(n, "/refs/") || strings.Contains(n, "/worktrees/")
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
	if m.cfg.fetch() && m.busyGit.CompareAndSwap(false, true) {
		go func() {
			defer m.busyGit.Store(false)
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
	if m.busyPR.CompareAndSwap(false, true) {
		go func() {
			defer m.busyPR.Store(false)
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
			prs, err := fetchPRs(slug, r.Account)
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
