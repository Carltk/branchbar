//go:build !windows

package main

import (
	"os/exec"
	"runtime"
)

func hideConsole(*exec.Cmd) {}

func openURL(u string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", u).Start()
	}
	return exec.Command("xdg-open", u).Start()
}
