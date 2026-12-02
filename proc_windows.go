//go:build windows

package main

import (
	"os/exec"
	"path/filepath"
	"syscall"
)

const createNoWindow = 0x08000000

// hideConsole keeps a GUI-subsystem app from flashing a console window for
// every git or gh it runs.
func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

func openFolder(dir string) error {
	return exec.Command("explorer.exe", filepath.FromSlash(dir)).Start()
}

func openURL(u string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
}
