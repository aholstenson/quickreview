# quickreview

quickreview shows the changes of your current branch in the terminal. You mark the lines that are wrong, write comments, and copy the review as Markdown for an agent.

## Install

```sh
go install github.com/aholstenson/quickreview@latest
```

You need git 2.31 or later.

## Use

```sh
quickreview            # compare with the main branch
quickreview develop    # compare with a different branch, tag or commit
```

1. Read the diff. All files are in one scrolling view.
2. Press `c` to comment on a line. Press `v` first to select more than one line. Press `f` to flag a line without text.
3. Press `y` to copy all open comments. Paste them into your agent.
4. When the agent is done, go back to quickreview. The new changes are there.
5. Press `r` on each comment that is done. The next copy does not include resolved comments.

Press `?` to see all keys. The mouse also works: click, drag to select lines, double-click to comment, and scroll.

## New changes

quickreview looks for changes every 2 seconds, and every 10 seconds when a different window has the focus. It shows them when no file changed for 2 seconds. While an agent works without a pause, it shows them every 10 seconds. The line under the cursor stays in place.

The diff does not change while you write a comment, select lines or use a dialog. `ctrl+r` always reads everything again.

## Move through the changes

These keys work from the diff and from all lists:

| Go to the previous or the next | Keys |
|---|---|
| File | `←` `→`, or `h` `l`, or `[` `]` |
| Commit | `shift+←` `shift+→`, or `,` `.` |
| Change | `D` `d`, or `{` `}` |
| Comment, or line with the search text | `N` `n` |

In a large branch, `pgdn` and `pgup` move one page, and `g` and `G` go to the start and the end. A scrollbar shows when the content does not fit. You can drag it.

In the comment editor, `enter` saves and `shift+enter` starts a new line. `ctrl+j` and `alt+enter` also start a new line, for terminals that do not report `shift+enter`. `esc` cancels.

## Find files, commits and text

Press `/` or `s` and type. It works on the panel that has the focus, so press `1`, `2`, `3` or `4` first to select a panel.

- **Files:** shows the files with these words in the path. The keys for the next and the previous file then go only through these files.
- **Commits:** shows the commits with these words in the subject or the author. The start of a hash also works. The keys for the next and the previous commit then go only through these commits.
- **Comments:** shows the comments with these words in the text or the path.
- **Diff:** goes to the lines with this text, also in folded files. `n` and `N` go to the next and the previous line.

`enter` keeps the filter or the search, and `esc` clears it. The case is important only when you type a capital letter.

## The copied text

`y` copies the open comments, and `p` shows this text first. The agent has the files, so each comment has only its place and your text:

```
Add a test for two clients behind the same proxy.

In `docs/limits.md`: Explain the default limit.

At `internal/server/middleware.go` around lines 25-27: Trim the key.
```

The code is also in the text when the agent cannot find it in the files: code that was removed, code that changed after the comment, and code that exists only in an old commit. A flag without text says "Check this."

## What the diff contains

The diff starts at the commit where your branch left the base branch, and ends at the files on your disk.

- **Uncommitted changes** are amber: a bar beside each line, a label on each block and a dot in the file list. This includes untracked files. `u` hides them.
- **One commit** shows when you select it in the Commits panel. `esc` goes back to all changes.
- **The base branch** is `main`, `master`, `trunk` or the default branch of `origin`. `b` selects a different one, and quickreview remembers it for the branch.

## Comments

quickreview saves the review of each branch in `.git/quickreview/`. Git does not commit this folder.

When the code moves, the comments move with it. When the code of a comment changes, the comment becomes outdated: it shows the old code, and stays open until you resolve it.

A comment on code that exists only in an old commit stays with that commit.

## Viewed files

`space` marks a file as viewed and folds it. The mark goes away when the change in that file is different.

## Settings

- `L` changes between a column on the left and a panel at the top. `+` and `-` change the size. quickreview remembers both.
- `--theme light` or `--theme dark` sets the colors. The default follows the background of the terminal.
- `ctrl+o` in a comment opens `$VISUAL` or `$EDITOR`.

In tmux, set `focus-events on`, so that the changes are there immediately when you return to the pane. In an SSH session, the terminal must permit programs to write to the clipboard.
