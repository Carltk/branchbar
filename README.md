# BranchBar

A small chip in the top bar that drops down a lane graph of a git repo: its
branches and how they relate, its worktrees, and the open pull requests on
GitHub, pinned to the branches they come from.

> ⭐ **Find it useful? Star or fork it.** It's how I know BranchBar is earning its place in someone else's top bar too, and it keeps me building.

![BranchBar dropped down from the top bar: three open PRs with CI and review state, worktrees, and the lane graph with branches, merges, tags and remotes; main and feat/dark-mode are marked ahead of the remote, and the commits that exist only locally have hollow dots](docs/hero.png)

- **Graph**: `git log --all`, newest 400 commits, coloured lanes with merge and
  fork lines, branch/remote/tag labels, subject, short hash, age. Redrawn
  within about half a second of any ref moving (branch, tag, HEAD, worktree).
- **Worktrees**: every linked worktree, its branch, and whether it is clean or
  has changes; a `wt` label on the commit each one has checked out.
- **Pushed or not**: each local branch says where it stands on the remote:
  `↑2` (two commits not pushed), `↓1` (one on the remote not pulled yet),
  `local` (never pushed) or `gone` (deleted on the remote); nothing means in
  sync. Commits on no remote branch at all get a hollow dot, and the status
  line counts them. A branch pushed without `-u` is compared with the remote
  branch of the same name.
- **Pull requests**: open PRs listed with CI state, draft and review status,
  and a badge on the branch head each one comes from. Click either to open it.
- **Details on right-click**: a commit row shows its full hash, author and
  date, parents, message and diffstat, and every branch (with its push state
  in words), remote, tag, worktree and PR on it. A PR shows its author,
  branches, review, each check by name, size, age and labels. A worktree shows
  its path, branch, HEAD commit and changes. Esc or a click elsewhere closes it.
- **Read-only**: the only git commands it runs are `log`, `worktree list`,
  `status --no-optional-locks`, `rev-parse`, `remote get-url`, `for-each-ref`,
  `rev-list`, `show` and `fetch`.

Click the chip to open the panel; click outside it or press Esc to close.
Click a tab to switch repo, a commit to copy its hash, a PR to open it.
Right-click a commit, PR or worktree for its details:

![A details card over the panel for the commit "Docs: install on Linux": full hash, author and date, parent, not pushed, branch main one commit ahead of origin/main, its worktree and the diffstat](docs/details.png)

Drag the grip to move the chip (it snaps to the top edge); right-click the
chip to quit.

On Linux the chip is an item in the top panel: double-click it to open the
panel window, double-click it again (or press Esc) to close it. GNOME's
AppIndicator extension passes only double-clicks to an app with no menu,
and no right-clicks at all, so quit from the panel: right-click a tab,
**Quit BranchBar**.

Click **+** at the end of the tabs to add a repo: pick any folder inside it.
Right-click a tab to remove that repo from the list or open its folder.
Either way the list saves straight to `config.json`.

## Install

Download the binary for your OS from the
[latest release](https://github.com/Carltk/branchbar/releases/latest) and
check it against `SHA256SUMS`.

- **Windows**: run `branchbar-windows-amd64.exe`. The chip appears at the top
  of the screen. To start it at logon, put a shortcut to it in
  `shell:startup`.
- **Linux**: a browser saves the download without its execute bit, so
  double-clicking it does nothing. Install it instead:

  ```sh
  install -Dm755 ~/Downloads/branchbar-linux-amd64 ~/.local/bin/branchbar
  ~/.local/bin/branchbar </dev/null >/dev/null 2>&1 &
  ```

  The chip shows in the top panel through the StatusNotifierItem protocol:
  KDE and most Wayland bars draw it as is; GNOME needs the AppIndicator
  extension (Ubuntu ships it on). With no tray host the panel opens as a
  plain window and closing it quits. To start at login, add an autostart
  entry (`~/.config/autostart/branchbar.desktop` with
  `Exec=<path>/branchbar`). Launching it again while it runs opens its
  panel. Built on Ubuntu 22.04, so it needs glibc 2.35 or newer, plus the
  Wayland or X11, EGL and xkbcommon libraries any desktop already has.

You also need `git` on the PATH, and the [GitHub CLI](https://cli.github.com/)
for pull requests.

## Platforms

| OS | State |
|----|-------|
| Windows | The chip floats top-most and drops the panel down. |
| Linux | The chip is a top-panel item; the panel opens as a window (Wayland lets no app place its own). |
| macOS | Untested. [Help wanted](https://github.com/Carltk/branchbar/issues/1). |

## Configure

The repo list lives in `config.json` in the user config dir
(`%AppData%\BranchBar` on Windows, `~/.config/BranchBar` on Linux;
`BRANCHBAR_DIR` overrides it). The first run writes an empty one. You can
edit it by hand for the optional fields below; if it fails to parse, the
panel says so and never writes over it.

```json
{
  "repos": [
    { "name": "app", "path": "D:/src/app" },
    { "name": "work", "path": "D:/src/work", "account": "my-work-login" }
  ],
  "pollSeconds": 60,
  "commits": 400
}
```

- `github` (`owner/repo`) is read from the `origin` remote when left out.
- `account` picks which `gh` login reads that repo's PRs, for repos only a
  second GitHub account can see. Log it in once with `gh auth login`; BranchBar
  takes its token from `gh auth token --user <account>` and passes it to `gh`
  only through the environment.
- `"auth": "git-credential"` reads PRs with whatever token git's own credential
  helper gives for that repo (asked from inside the repo, so repo-local helpers
  count), instead of a `gh` login. Use it when git authenticates as something
  `gh` doesn't know, such as a GitHub App installation token. It overrides
  `account`. A GitHub App needs read access to Pull requests, Checks, Commit
  statuses and Actions for the CI badges.
- `"fetch": false` stops the periodic `git fetch --all --prune`.

PRs need the [GitHub CLI](https://cli.github.com/) on the PATH.

## Build

```sh
go test ./...
# Windows
GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-H windowsgui -s -w" -o bin/branchbar.exe .
# Linux, on Linux: Gio needs cgo and its headers there (see .github/workflows)
go build -o bin/branchbar .
```

Flags: `-open` starts with the panel open, `-repo NAME` starts on that repo,
`-log FILE` writes a debug log.

## License

MIT
