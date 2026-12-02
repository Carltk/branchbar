//go:build !windows

package main

import (
	"os/exec"
	"runtime"
	"syscall"
)

// hideConsole starts the child in its own session, with no controlling
// terminal, so ssh cannot stop to ask for a passphrase or host key on
// /dev/tty when BranchBar was launched from a terminal.
func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func openFolder(dir string) error { return openURL(dir) }

func openURL(u string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, u)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reap it, or each click leaves a zombie
	return nil
}
