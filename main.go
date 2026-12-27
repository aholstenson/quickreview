// Command quickreview compares the current branch with a base branch, and
// collects review comments to give to an agent.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime/debug"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"github.com/aholstenson/quickreview/internal/git"
	"github.com/aholstenson/quickreview/internal/ui"
)

const usage = `quickreview shows the changes of the current branch and collects your comments.

Usage:
  quickreview [flags] [base]

base is the branch, tag or commit to compare with. The default is the main
branch of the repository.

Flags:
`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "quickreview:", err)
		os.Exit(1)
	}
}

func run() error {
	flags := flag.NewFlagSet("quickreview", flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprint(flags.Output(), usage)
		flags.PrintDefaults()
	}
	theme := flags.String("theme", "auto", "colors: auto, light or dark")
	version := flags.Bool("version", false, "show the version")
	if err := flags.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		os.Exit(2)
	}
	if *version {
		v := "unknown"
		if info, ok := debug.ReadBuildInfo(); ok {
			v = info.Main.Version
		}
		fmt.Println("quickreview", v)
		return nil
	}
	if *theme != "auto" && *theme != "light" && *theme != "dark" {
		return fmt.Errorf("unknown theme %q, use auto, light or dark", *theme)
	}
	if flags.NArg() > 1 {
		return errors.New("give only one base branch")
	}
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		return errors.New("this program needs a terminal")
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repo, err := git.Open(ctx, dir)
	if err != nil {
		return err
	}
	_, err = tea.NewProgram(ui.New(ctx, repo, ui.Options{
		Base:     flags.Arg(0),
		Theme:    *theme,
		Settings: ui.LoadSettings(),
	})).Run()
	return err
}
