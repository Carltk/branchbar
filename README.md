# BranchBar

A small chip in the top bar that drops down a lane graph of a git repo: its
branches and how they relate, its worktrees, and the open pull requests on
GitHub, pinned to the branches they come from.

- **Graph**: `git log --all`, newest 400 commits, coloured lanes with merge and
  fork lines, branch/remote/tag labels, subject, short hash, age. Redrawn
  within about half a second of any ref moving (branch, tag, HEAD, worktree).
- **Worktrees**: every linked worktree, its branch, and whether it is clean or
  has changes; a `wt` label on the commit each one has checked out.
- **Pull requests**: open PRs listed with CI state, draft and review status,
  and a badge on the branch head each one comes from. Click either to open it.
- **Read-only**: the only git commands it runs are `log`, `worktree list`,
  `status --no-optional-locks`, `rev-parse`, `remote get-url` and `fetch`.

Click the chip to open the panel; click outside it or press Esc to close.
Click a tab to switch repo, a commit to copy its hash, a PR to open it.
Drag the grip to move the chip (it snaps to the top edge); right-click the
chip to quit.

Click **+** at the end of the tabs to add a repo: pick any folder inside it.
Right-click a tab to remove that repo from the list or open its folder.
Either way the list saves straight to `config.json`.

## Platforms

| OS | State |
|----|-------|
| Windows | The chip floats top-most and drops the panel down. |
| Linux | The panel opens as a window; a top-panel item to open it is next. Build on Linux (Gio needs cgo there). |
| macOS | Untested. Help wanted. |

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
- `"fetch": false` stops the periodic `git fetch --all --prune`.

PRs need the [GitHub CLI](https://cli.github.com/) on the PATH.

## Build

```sh
go test ./...
# Windows
GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-H windowsgui -s -w" -o bin/branchbar.exe .
# Linux (on Linux)
go build -o bin/branchbar .
```

Flags: `-open` starts with the panel open, `-repo NAME` starts on that repo,
`-log FILE` writes a debug log.
