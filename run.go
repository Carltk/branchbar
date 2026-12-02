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
	// A timed-out git leaves children (ssh, credential helpers) holding the
	// pipes; without WaitDelay, Run waits for them however long they take.
	cmd.WaitDelay = 2 * time.Second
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

// firstArg is the subcommand, for error messages: the first argument that
// is neither a flag nor the value of a leading -c.
func firstArg(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-c":
			i++
		case !strings.HasPrefix(a, "-"):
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

// credentialToken asks git's credential helper chain, from inside the repo,
// for the github.com password of slug, as `git fetch` there would get it.
// Read-only: it never calls `credential approve` or `reject`.
func credentialToken(dir, slug string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "credential", "fill")
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = append(os.Environ(), quietEnv...)
	cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\npath=" + slug + ".git\n\n")
	hideConsole(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git credential: no token for %s", slug)
	}
	if tok := credentialPassword(out.String()); tok != "" {
		return tok, nil
	}
	return "", fmt.Errorf("git credential: no token for %s", slug)
}

// credentialPassword is the password field of `git credential fill` output.
func credentialPassword(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if p, ok := strings.CutPrefix(strings.TrimRight(l, "\r"), "password="); ok {
			return p
		}
	}
	return ""
}

// fetchPRsFor picks the token source for one configured repo.
func fetchPRsFor(r Repo, slug string) ([]PR, error) {
	if r.Auth == "git-credential" {
		tok, err := credentialToken(r.Path, slug)
		if err != nil {
			return nil, err
		}
		return fetchPRsEnv(slug, []string{"GH_TOKEN=" + tok})
	}
	return fetchPRs(slug, r.Account)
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
	return fetchPRsEnv(slug, env)
}

func fetchPRsEnv(slug string, env []string) ([]PR, error) {
	// For the README art (tools/demo): PRs from a file of `gh pr list --json`
	// output instead of GitHub.
	if f := os.Getenv("BRANCHBAR_DEMO_PRS"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		return parsePRs(b)
	}
	out, err := run(30*time.Second, "", env, "gh", prArgs(slug)...)
	if err != nil {
		return nil, err
	}
	return parsePRs(out)
}
