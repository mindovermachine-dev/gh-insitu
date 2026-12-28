package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mindovermachine-dev/gh-insitu/internal/githubprovider"
	insitu "github.com/mindovermachine-dev/insitu-core"
)

const usage = `Usage:
  gh insitu list [--waves] [--tasks]
  gh insitu wave <wave-id>... [--describe [--detailed]] [--verbose] [--append-only] [--die-on-error[=BOOL]] [--mark-pending]
  gh insitu task <task-id> [--describe [--detailed]] [--verbose] [--append-only] [--timeout DURATION]
  gh insitu fetch [--sync]

Run configured InSitu tasks and waves, or refresh/sync remote inventories.
`

var commandHelp = map[string]string{
	"list":  "Usage: gh insitu list [--waves] [--tasks]\nList waves (the default), tasks, or both.\n",
	"wave":  "Usage: gh insitu wave <wave-id>... [--describe [--detailed]] [--verbose] [--append-only] [--die-on-error[=BOOL]] [--mark-pending]\nRun or describe waves; --mark-pending requires GitHub Actions.\n",
	"task":  "Usage: gh insitu task <task-id> [--describe [--detailed]] [--verbose] [--append-only] [--timeout DURATION]\nRun or describe a task.\n",
	"fetch": "Usage: gh insitu fetch [--sync]\nRefresh the lock from the manifest, or restore its exact contents with --sync.\n",
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, ".", githubprovider.New()))
}

func run(args []string, stdout, stderr io.Writer, projectDir string, provider insitu.RemoteProvider) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if args[0] == "help" {
		if len(args) == 1 {
			fmt.Fprint(stdout, usage)
			return 0
		}
		if len(args) == 2 {
			if help, ok := commandHelp[args[1]]; ok {
				fmt.Fprint(stdout, help)
				return 0
			}
		}
		fmt.Fprintln(stderr, "unknown help topic")
		return 2
	}
	if containsHelp(args[1:]) {
		if help, ok := commandHelp[args[0]]; ok {
			fmt.Fprint(stdout, help)
			return 0
		}
	}

	ctx := context.Background()
	switch args[0] {
	case "wave":
		return runWaves(ctx, args[1:], stdout, stderr, projectDir, provider)
	case "task":
		return runTask(ctx, args[1:], stdout, stderr, projectDir, provider)
	case "list":
		return listProject(ctx, args[1:], stdout, stderr, projectDir, provider)
	case "fetch":
		if len(args) > 2 || (len(args) == 2 && args[1] != "--sync") {
			fmt.Fprint(stderr, usage)
			return 2
		}
		options, err := projectOptions(projectDir, provider)
		if err != nil {
			return reportError(stderr, err)
		}
		if len(args) == 2 {
			err = insitu.Sync(ctx, options)
			if err != nil && errors.Is(err, os.ErrNotExist) {
				if _, statErr := os.Stat(filepath.Join(options.ProjectDir, "insitu.inventory.lock")); errors.Is(statErr, os.ErrNotExist) {
					err = fmt.Errorf("no inventory lock; run gh insitu fetch: %w", err)
				}
			}
		} else {
			err = insitu.RefreshLock(ctx, options)
		}
		if err != nil {
			return reportError(stderr, err)
		}
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func projectOptions(projectDir string, provider insitu.RemoteProvider) (insitu.Options, error) {
	if strings.TrimSpace(projectDir) == "" {
		return insitu.Options{}, errors.New("project directory must be specified")
	}
	controlDir := filepath.Join(projectDir, ".insitu")
	for _, name := range []string{"insitu.yml", "insitu.inventory.yml", "insitu.inventory.lock"} {
		_, err := os.Stat(filepath.Join(controlDir, name))
		if err == nil {
			return insitu.Options{ProjectDir: controlDir, Provider: provider}, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return insitu.Options{}, fmt.Errorf("inspect control file %q: %w", filepath.Join(controlDir, name), err)
		}
	}
	return insitu.Options{ProjectDir: projectDir, Provider: provider}, nil
}

func loadProject(ctx context.Context, projectDir string, provider insitu.RemoteProvider) (*insitu.Project, error) {
	options, err := projectOptions(projectDir, provider)
	if err != nil {
		return nil, err
	}
	project, err := insitu.LoadProject(ctx, options)
	if err != nil {
		return nil, err
	}
	project.Dir, err = filepath.Abs(projectDir)
	if err != nil {
		return nil, fmt.Errorf("resolve project directory: %w", err)
	}
	return project, nil
}

func containsHelp(args []string) bool {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}

func reportError(stderr io.Writer, err error) int {
	if err == nil {
		return 0
	}
	var joined interface{ Unwrap() []error }
	if errors.As(err, &joined) {
		parts := make([]string, 0)
		for _, cause := range joined.Unwrap() {
			parts = append(parts, cause.Error())
		}
		fmt.Fprintln(stderr, strings.Join(parts, "\n"))
	} else {
		fmt.Fprintln(stderr, err)
	}
	return 1
}
