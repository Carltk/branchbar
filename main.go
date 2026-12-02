// BranchBar is a small top-bar chip that drops down a lane graph of a git
// repo: its branches and how they relate, its worktrees, and the open pull
// requests on GitHub, pinned to the branches they come from.
//
// Repos come from a fixed list in the config file (see README). The graph is
// read locally with git and redrawn whenever a ref moves; remotes are fetched
// and PRs read through the GitHub CLI on a poll.
//
//	branchbar                 run
//	branchbar -open           start with the panel open
//	branchbar -repo NAME      start on this configured repo
//	branchbar -log FILE       write a debug log
package main

import (
	"flag"
	"log"
	"os"
)

func main() {
	open := flag.Bool("open", false, "start with the panel open")
	repo := flag.String("repo", "", "start on this configured repo")
	logFile := flag.String("log", "", "write a debug log to this file")
	flag.Parse()

	log.SetOutput(os.Stderr)
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	if *logFile != "" {
		if f, err := os.Create(*logFile); err == nil {
			log.SetOutput(f)
		}
	}

	cfg, err := loadConfig()
	if err != nil {
		log.Printf("config %s: %v", configPath(), err)
	}
	st := loadState()
	if *repo != "" {
		st.Selected = *repo
	}
	m := newModel(cfg, st)
	if err != nil {
		m.cfgErr = err.Error()
	}
	log.Printf("config %s: %d repos", configPath(), len(cfg.Repos))
	runApp(m, *open)
}
