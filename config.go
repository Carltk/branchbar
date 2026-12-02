package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Repo is one entry in the fixed list the picker offers.
type Repo struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// GitHub is "owner/repo"; empty means read it from the origin remote.
	GitHub string `json:"github,omitempty"`
	// Account is the gh login whose token reads this repo's PRs; empty means
	// gh's active account.
	Account string `json:"account,omitempty"`
	// Auth "git-credential" reads PRs with the token git's own credential
	// helper hands out for this repo (run in the repo, so repo-local helpers
	// apply), instead of a gh login. Use it when git authenticates as
	// something gh doesn't know, such as a GitHub App. Overrides Account.
	Auth string `json:"auth,omitempty"`
}

type Config struct {
	Repos []Repo `json:"repos"`
	// PollSeconds is how often remotes are fetched and PRs re-read.
	PollSeconds int `json:"pollSeconds,omitempty"`
	// Commits is how many of the newest commits the graph shows.
	Commits int `json:"commits,omitempty"`
	// Fetch turns the periodic `git fetch` off when false.
	Fetch *bool `json:"fetch,omitempty"`
}

func (c Config) poll() int {
	if c.PollSeconds < 15 {
		return 60
	}
	return c.PollSeconds
}

func (c Config) commits() int {
	if c.Commits <= 0 {
		return 400
	}
	return c.Commits
}

func (c Config) fetch() bool { return c.Fetch == nil || *c.Fetch }

// State is what the app remembers between runs.
type State struct {
	Selected string `json:"selected,omitempty"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	HasPos   bool   `json:"hasPos"`
}

func configDir() string {
	if d := os.Getenv("BRANCHBAR_DIR"); d != "" {
		return d
	}
	d, err := os.UserConfigDir()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, "BranchBar")
}

func configPath() string { return filepath.Join(configDir(), "config.json") }
func statePath() string  { return filepath.Join(configDir(), "state.json") }

// loadConfig reads the config, writing an empty one with an example the
// first time so there is a file to edit.
func loadConfig() (Config, error) {
	var c Config
	b, err := os.ReadFile(configPath())
	if errors.Is(err, fs.ErrNotExist) {
		c = Config{Repos: []Repo{}, PollSeconds: 60, Commits: 400}
		_ = writeJSON(configPath(), c)
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

func loadState() State {
	var s State
	if b, err := os.ReadFile(statePath()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func saveState(s State) error { return writeJSON(statePath(), s) }

// writeJSON writes beside the target and renames, so a crash mid-write never
// leaves a truncated file.
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// A unique temp name: the window thread and the model both save state.
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(append(b, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(tmp)
		return werr
	}
	return os.Rename(tmp, path)
}
