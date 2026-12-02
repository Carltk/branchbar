#!/bin/sh
# Builds the demo repo the README picture is taken of: branches that fork and
# merge, tags, a remote that is behind, two worktrees, and (with prs.json via
# BRANCHBAR_DEMO_PRS) three PRs in different states.
#
#   sh tools/demo/demo.sh <empty dir>      e.g. D:/src
#
# Then point a config at <dir>/orbit with "fetch": false and run
#   BRANCHBAR_DEMO_PRS=tools/demo/prs.json branchbar -open
set -eu
# hero.html frames a capture of the panel, saved next to it as panel.png, for
# docs/hero.png: chrome --headless=new --window-size=1500,960 --screenshot=hero.png hero.html
root=${1:?usage: demo.sh <empty dir>}
mkdir -p "$root" && cd "$root"
now=$(date +%s)
r=orbit

at() { # at <days ago> <author> git args...
	d=$((now - $1 * 86400)); a=$2; shift 2
	GIT_AUTHOR_DATE="@$d +1000" GIT_COMMITTER_DATE="@$d +1000" \
		git -C "$r" -c user.name="$a" -c user.email="$a@example.com" "$@"
}
n=0
c() { # c <days ago> <author> <subject>; one new file each, so merges never conflict
	n=$((n + 1))
	echo "$3" >"$r/change-$n.txt"
	git -C "$r" add -A
	at "$1" "$2" commit -qm "$3"
}
sw() { git -C "$r" switch -q "$@"; }
merge() { # merge <days ago> <author> <branch> <subject>
	at "$1" "$2" merge -q --no-ff "$3" -m "$4"
}

git init -q -b main "$r"
git -C "$r" config core.autocrlf false
c 40 ann "Project skeleton"
c 38 ben "Router and config loader"
git -C "$r" tag v1.0.0
sw -c feat/export
c 34 chen "CSV export"
c 31 chen "Export: stream large files"
sw main
c 32 ben "Fix config reload race"
merge 30 ann feat/export "Merge feat/export"
git -C "$r" tag v1.1.0
git -C "$r" branch -q -d feat/export
sw -c feat/search
c 27 ann "Search index over titles"
sw main
c 25 ben "Bump dependencies"
sw -c fix/login-timeout
c 22 ben "Retry the token refresh once"
sw main
c 20 chen "Cache user avatars"
git -C "$r" tag v1.2.0
sw feat/search
merge 18 ann main "Merge main into feat/search"
c 15 ann "Fuzzy matching with ranks"
sw fix/login-timeout
c 12 ben "Sign out cleanly when refresh fails"
sw main
sw -c feat/dark-mode
c 10 chen "Dark theme tokens"
sw main
c 8 ann "Keyboard shortcuts for the sidebar"
sw feat/search
c 6 ann "Search: highlight matches"
sw feat/dark-mode
c 4 chen "Follow the system theme"
sw main
c 3 ben "Docs: install on Linux"

# A remote that is one commit behind on main and dark-mode.
git init -q --bare origin.git
git -C "$r" remote add origin "$root/origin.git"
git -C "$r" push -q origin main~1:refs/heads/main feat/search fix/login-timeout feat/dark-mode~1:refs/heads/feat/dark-mode
git -C "$r" fetch -q origin
git -C "$r" remote set-url origin https://github.com/example/orbit.git

# Work in progress on the newest dark-mode commit, after the push.
sw feat/dark-mode
c 0 chen "Dark mode toggle in settings"
sw main

# Two worktrees: search with uncommitted edits, a clean hotfix checkout.
git -C "$r" worktree add -q ../orbit-search feat/search
printf 'wip\n' >>orbit-search/change-1.txt
printf 'a\n' >orbit-search/notes.md
printf 'b\n' >orbit-search/todo.md
git -C "$r" worktree add -q --detach ../orbit-hotfix v1.2.0
echo "demo repo at $root/$r"
