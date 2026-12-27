# quickreview

`quickreview` shows the changes of your current Git branch in the terminal. You review the changes an agent made, write comments on specific lines, and copy the review as Markdown to give back to the agent.

![The changed files, commits and comments on the left, and a diff with a comment on the right](docs/images/review.png)

## Install

You need Git 2.31 or later and Go 1.27.3 or later.

Install `quickreview` with Go:

```sh
go install github.com/aholstenson/quickreview@latest
```

## Quick start

Start `quickreview` in a Git repository:

```sh
quickreview            # compare with the main branch
quickreview develop    # compare with a different branch, tag, or commit
```

Follow this loop to review changes with an agent:

1. Read the diff. All changed files appear in one scrolling view.
2. Press `c` to comment on a line, `v` to select multiple lines first, or `f` to flag a line without text.
3. Press `y` to copy your new comments as Markdown, then paste them into your agent.
4. Return to `quickreview` when the agent finishes, and press `S` to see only what changed since your review.
5. Press `r` on each fixed comment to mark it as resolved.
6. Add more comments and press `y` again. The agent gets only the new and edited comments.

The bar at the bottom shows the main keys for the item at the cursor. Its right side shows the next step of the review, for example `y copies 2 comments`. Press `?` at any time to open the full key list.

## Key reference

The following tables list every key from the help overlay.

### Moving

| Key | Action |
| --- | --- |
| `j`, `k`, `↑`, `↓` | Move one line |
| `ctrl+d`, `ctrl+u` | Move half a page |
| `g`, `G` | Go to the top or end |
| `←`, `→`, `h`, `l` | Go to the previous or next file |
| `shift+←`, `shift+→`, `,`, `.` | Go to the previous or next commit |
| `D`, `d` | Go to the previous or next change |
| `N`, `n` | Go to the previous or next comment |

You can also use `pgdn` and `pgup` to move one page, or drag the scrollbar when it appears.

### Finding

| Key | Action |
| --- | --- |
| `/`, `s` | Filter the focused list or search the diff |
| `N`, `n` | Go to the previous or next match |
| `esc` | Clear the filter or search |

Finding applies to the focused panel (`1`, `2`, `3`, or `4`):

- **Files**: Filters to paths that match your text. File navigation then moves only through matching files.
- **Commits**: Filters by commit subject, author, or the start of a commit hash. Commit navigation then moves only through matching commits.
- **Comments**: Filters by comment text or file path.
- **Diff**: Searches for matching text across all lines, including folded files.

Press `enter` to keep the filter or search. Case matters only when you type a capital letter.

### Reviewing

| Key | Action |
| --- | --- |
| `v` | Select lines |
| `J`, `K` | Extend selection down or up |
| `c` | Comment on a line or range |
| `C` | Comment on the current file |
| `R` | Comment on the whole review |
| `f` | Flag a line without a comment |
| `e`, `x` | Edit or delete a comment |
| `r` | Resolve or reopen a comment |
| `H` | Show or hide resolved comments |
| `space` | Mark the current file as viewed |
| `enter` | Fold or show a file, or show hidden lines |
| `o` | Open the file at the current line in `$VISUAL` or `$EDITOR` |
| `p` | Preview the Markdown that `y` copies |
| `y` | Copy new and edited comments and end the review |
| `Y` | Copy all open comments and end the review |

In the comment editor, `enter` saves the comment, `shift+enter` (or `ctrl+j` or `alt+enter`) starts a new line, `ctrl+o` opens `$VISUAL` or `$EDITOR`, and `esc` cancels.

### Panels

| Key | Action |
| --- | --- |
| `tab` | Switch to the next panel |
| `1`, `2`, `3` | Focus Files, Commits, or Comments |
| `4` | Focus the diff |
| `L` | Switch between a left column and a top panel |
| `+`, `-` | Change the panel size |

### Comparison

| Key | Action |
| --- | --- |
| `B` | Switch the reviewed branch |
| `b` | Choose the base branch |
| `u` | Show or hide uncommitted changes |
| `w` | Show or hide whitespace changes |
| `S` | Show only the changes since your last review, or all changes |
| `ctrl+r` | Reload changes |
| `q` | Quit |

### Mouse

| Action | Result |
| --- | --- |
| Click | Select an item or a key hint |
| Drag | Select lines |
| Double-click | Comment, edit, fold, or show hidden lines |
| Wheel | Scroll under the pointer |

## Copied review text

`y` copies new and edited comments to the clipboard, and `p` previews the Markdown first. Resolved comments are left out.

After a copy, each copied comment shows `sent`, and the next `y` leaves it out. A sent comment stays open until you resolve it. `y` copies it again after one of these changes:

- You edit its text.
- You resolve it and then reopen it, for example because the fix is not correct.

Press `Y` to copy all open comments, for example to start a new agent or when the first paste failed.

![The Markdown preview of a review with three comments](docs/images/preview.png)

Because the agent already has the files, each comment contains only its location and your text:

```markdown
Add a test for two clients behind the same proxy.

In `docs/limits.md`: Explain the default limit.

At `internal/server/middleware.go` around lines 25-27: Trim the key.
```

`quickreview` includes a code block only when the agent cannot find the code in the working tree: removed code, code that changed after you commented, or code that exists only in an old commit. A flag without text appears as `Check this.`.

## What the diff contains

The diff starts at the commit where your branch left the base branch and ends at the files on disk.

- **Uncommitted changes**: Shown in amber with a bar beside each line, a label on each block, and a dot in the file list. This includes untracked files. Press `u` to hide them.
- **Changed words**: Have a stronger color when a line is a new version of a removed line.
- **Single commit**: Select a commit in the Commits panel to view only that commit. Press `esc` to return to all changes.
- **Since your last review**: Press `S`, or select this row in the Commits panel, to view only what changed after you pressed `y` or `Y`.
- **Base branch**: The default is the default branch of `origin`, then `main`, `master`, or `trunk`. Press `b` to choose a different branch, or to type a tag or commit. `quickreview` remembers your choice for each branch. The list starts with the default branch, then shows the branches that you compared with before, the branches in a worktree, and the other branches by last use.

## Switch the reviewed branch

Press `B`, or click the branch name in the title, to review a different branch. Type a part of the name of the branch or of its worktree folder, then press `enter`.

![The dialog to switch the branch, with one branch in a worktree and two other branches](docs/images/switch-branch.png)

- **Order**: Branches in a worktree are first, then the other local branches, then the remote branches. The branch that you, an agent, or a review used last is at the top of each group. The main branch is at the end of its group.
- **Branch in a worktree**: `quickreview` reads the files in that worktree, with uncommitted changes. A worktree with a detached `HEAD` is also in the list, with its short commit hash as the name.
- **Other branches**: `quickreview` shows only the commits, and the title shows `not checked out`. It does not check out the branch, so your files do not change. `o` cannot open files of this branch.

Each branch keeps its own comments and base branch. A base branch from the command line applies only to the worktree where you started `quickreview`.

## Show more context

The diff shows three lines around each change. Rows with `⋯` show where lines are hidden. Move to such a row and press `enter`:

- Each press shows up to 20 more lines. Between two changes, half of them come from each end.
- You can comment on these lines too.
- The lines stay open when the diff updates. Fold the file to hide them again.

Press `o` to open the file at the current line in your editor. When you close the editor, the diff shows your changes.

## Hide whitespace changes

Press `w` when an agent changed the indent of a block. A line that changed only its whitespace then shows as context, and a file with no other changes shows `Only whitespace changes`. The title shows `whitespace hidden` until you press `w` again.

Whitespace changes stay visible in a block that also has more than 1500 other changed lines.

## Changes since your last review

When you press `y` or `Y`, `quickreview` also saves the current files, with uncommitted changes and untracked files. This works without comments to copy too. Press `S` to compare the files on disk with the saved files:

![The changes since the last review, with the fixed code above the comment that asked for it](docs/images/since-review.png)

- The view shows only new changes, also when the agent commits them. It fills while the agent works.
- A comment on code that changed shows beside the old code, so that you can check the fix and press `r`.
- After a rebase or a merge, files that only the base branch changed are left out. A file that both branches changed can also show changes from the base branch.

Each `y` or `Y` replaces the saved files of the branch. If files changed that `quickreview` did not show yet, the key copies your comments but does not save the files. Read the new changes, then press `y` again.

The saved files are in the Git objects of your repository, under the reference `refs/quickreview/`. Your index, branches and commits do not change. A normal `git push` does not send the saved files, but `git push --mirror` does.

## Automatic updates

`quickreview` checks the repository for changes every 2 seconds, and every 10 seconds when another window has focus. It updates the diff after no file changes for 2 seconds. While an agent edits files continuously, `quickreview` updates the diff every 10 seconds.

The line under your cursor stays in place during an update. The diff does not update while you write a comment, select lines, or use a dialog. Press `ctrl+r` to read everything again immediately.

## Comments and where they are saved

`quickreview` saves the review for each branch under `.git/quickreview/`. Git does not commit this directory.

When code moves, comments move with it. When the code for a comment changes, the comment becomes outdated, shows the old code, and stays open until you resolve it. A comment on code that exists only in an old commit stays on that commit.

## Generated files

Lockfiles, such as `package-lock.json`, `Cargo.lock` and `go.sum`, and other generated files start folded. Move to the file and press `enter` to show its changes. The file then stays open when the diff updates.

`quickreview` reads the `linguist-generated` attribute, the same as GitHub. Set it in `.gitattributes` to select which files start folded:

```gitattributes
# Fold the files in this folder.
gen/** linguist-generated
# Show this lockfile.
go.sum -linguist-generated
```

## Viewed files

Press `space` to mark a file as viewed and fold it. The viewed mark clears automatically if the change in that file changes. Press `S` to read only the new part of such a file.

## Settings and command-line flags

`quickreview` remembers your layout settings (column or top panel, and panel size).

You can pass these command-line flags:

| Flag | Description |
| --- | --- |
| `--theme` | Color theme: `auto`, `light`, or `dark`. Default is `auto`, which follows your terminal background. |
| `--version` | Print the version and exit. |

## tmux and SSH notes

In `tmux`, set `focus-events on` so `quickreview` detects changes immediately when you return to the pane.

In an SSH session, your terminal must allow programs to write to the clipboard.
