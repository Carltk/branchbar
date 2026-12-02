package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// quietEnv stops git, its credential helper and gh from ever asking for
// anything: there is no terminal to answer them, so a prompt would hang.
var quietEnv = []string{
	"GIT_TERMINAL_PROMPT=0",
	"GCM_INTERACTIVE=never",
	"GIT_ASKPASS=",
	"SSH_ASKPASS=",
	"GH_PROMPT_DISABLED=1",
	"GH_NO_UPDATE_NOTIFIER=1",
	"NO_COLOR=1",
}

// run executes name with args as an argument array (never through a shell)
// and returns stdout. extraEnv is appended last, so it wins.
func run(timeout time.Duration, dir string, extraEnv []string, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), quietEnv...), extraEnv...)
	hideConsole(cmd)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		if msg == "" {
			msg = err.Error()
		}
		return out.Bytes(), fmt.Errorf("%s %s: %s", name, firstArg(args), msg)
	}
	return out.Bytes(), nil
}

func firstArg(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

func git(dir string, timeout time.Duration, args ...string) ([]byte, error) {
	return run(timeout, dir, nil, "git", args...)
}

// ghToken is the stored token for one gh login. It goes to gh only through
// GH_TOKEN in the child's environment, never on a command line or in a URL.
func ghToken(account string) (string, error) {
	out, err := run(10*time.Second, "", nil, "gh", "auth", "token", "--user", account)
	if err != nil {
		return "", fmt.Errorf("no gh login for %s (run: gh auth login)", account)
	}
	return strings.TrimSpace(string(out)), nil
}

func fetchPRs(slug, account string) ([]PR, error) {
	var env []string
	if account != "" {
		tok, err := ghToken(account)
		if err != nil {
			return nil, err
		}
		env = []string{"GH_TOKEN=" + tok}
	}
	out, err := run(30*time.Second, "", env, "gh", prArgs(slug)...)
	if err != nil {
		return nil, err
	}
	return parsePRs(out)
}
