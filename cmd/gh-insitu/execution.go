package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	insitu "github.com/mindovermachine-dev/insitu-core"
)

type executionOptions struct {
	verbose     bool
	markPending bool
}

func parseExecutionArgs(args []string, waves bool) ([]string, executionOptions, error) {
	options := executionOptions{verbose: inActions()}
	var names []string
	for _, arg := range args {
		switch arg {
		case "--verbose":
			options.verbose = true
		case "--append-only":
			// Output is append-only, including in noninteractive environments.
		case "--mark-pending":
			if !waves {
				return nil, options, errors.New("--mark-pending is only valid for waves")
			}
			options.markPending = true
		default:
			if strings.HasPrefix(arg, "-") || arg == "" {
				return nil, options, fmt.Errorf("unknown option %q", arg)
			}
			names = append(names, arg)
		}
	}
	if len(names) == 0 || (!waves && len(names) != 1) {
		return nil, options, errors.New("expected a task or wave identifier")
	}
	if options.markPending && !inActions() {
		return nil, options, errors.New("--mark-pending is only valid inside a GitHub Actions workflow")
	}
	return names, options, nil
}

func runWaves(ctx context.Context, args []string, stdout, stderr io.Writer, projectDir string, provider insitu.RemoteProvider) int {
	names, options, err := parseExecutionArgs(args, true)
	if err != nil {
		return reportError(stderr, err)
	}
	project, err := loadProject(ctx, projectDir, provider)
	if err != nil {
		return reportError(stderr, err)
	}
	status, err := statusForEnvironment()
	if err != nil {
		return reportError(stderr, err)
	}
	if options.markPending {
		tasks, err := selectedTasks(project, names)
		if err != nil {
			return reportError(stderr, err)
		}
		for _, task := range tasks {
			if err := status.set(ctx, task, "pending"); err != nil {
				return reportError(stderr, err)
			}
		}
		return 0
	}
	observer := &executionObserver{ctx: ctx, stdout: stdout, stderr: stderr, tasks: project.Tasks, status: status, verbose: options.verbose}
	failed := false
	for _, name := range names {
		wave, ok := project.Waves[name]
		if !ok {
			return reportError(stderr, fmt.Errorf("unknown wave %q", name))
		}
		fmt.Fprintf(stdout, "\n🔍 %s\n", displayName(wave.Name, wave.ID))
		result := insitu.RunWavesWithObserver(ctx, project, observer, name)
		if result.Failed() {
			failed = true
			reportError(stderr, result.Error())
			die := project.Defaults.DieOnError
			if wave.DieOnError != nil {
				die = wave.DieOnError
			}
			if die == nil || *die {
				break
			}
		}
	}
	return reportSummary(stdout, failed)
}

func runTask(ctx context.Context, args []string, stdout, stderr io.Writer, projectDir string, provider insitu.RemoteProvider) int {
	names, options, err := parseExecutionArgs(args, false)
	if err != nil {
		return reportError(stderr, err)
	}
	project, err := loadProject(ctx, projectDir, provider)
	if err != nil {
		return reportError(stderr, err)
	}
	status, err := statusForEnvironment()
	if err != nil {
		return reportError(stderr, err)
	}
	observer := &executionObserver{ctx: ctx, stdout: stdout, stderr: stderr, tasks: project.Tasks, status: status, verbose: options.verbose}
	result := insitu.RunTaskWithObserver(ctx, project, names[0], observer)
	if result.Failed() {
		reportError(stderr, result.Error())
	}
	return reportSummary(stdout, result.Failed())
}

func selectedTasks(project *insitu.Project, names []string) ([]insitu.Task, error) {
	var tasks []insitu.Task
	seen := make(map[string]bool)
	var collect func(string) error
	collect = func(id string) error {
		if task, ok := project.Tasks[id]; ok {
			if !seen[id] {
				seen[id] = true
				tasks = append(tasks, task)
			}
			return nil
		}
		wave, ok := project.Waves[id]
		if !ok {
			return fmt.Errorf("unknown wave or task %q", id)
		}
		for _, entry := range wave.Entries {
			if err := collect(entry.ID); err != nil {
				return err
			}
		}
		return nil
	}
	for _, name := range names {
		if _, ok := project.Waves[name]; !ok {
			return nil, fmt.Errorf("unknown wave %q", name)
		}
		if err := collect(name); err != nil {
			return nil, err
		}
	}
	return tasks, nil
}

type executionObserver struct {
	mu      sync.Mutex
	ctx     context.Context
	stdout  io.Writer
	stderr  io.Writer
	tasks   map[string]insitu.Task
	status  *commitStatus
	verbose bool
}

func (o *executionObserver) TaskStarted(task insitu.Task) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.status != nil {
		return o.status.set(o.ctx, task, "pending")
	}
	return nil
}

func (o *executionObserver) TaskFinished(result insitu.TaskResult) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	task := o.tasks[result.Task]
	icon, state := "✅", "success"
	if result.Err != nil {
		icon, state = "❌", "failure"
	}
	fmt.Fprintf(o.stdout, "   %s %s (%.1fs)\n", icon, displayName(task.Name, task.ID), result.Duration.Seconds())
	if o.verbose || result.Err != nil {
		if result.Stdout != "" {
			fmt.Fprintln(o.stdout)
			fmt.Fprint(o.stdout, result.Stdout)
		}
		if result.Stderr != "" {
			fmt.Fprintln(o.stderr)
			fmt.Fprint(o.stderr, result.Stderr)
		}
	}
	if o.status != nil {
		return o.status.set(o.ctx, task, state)
	}
	return nil
}

func reportSummary(stdout io.Writer, failed bool) int {
	if failed {
		fmt.Fprintln(stdout, "\n❌ Some checks failed")
		return 1
	}
	fmt.Fprintln(stdout, "\n✅ All checks passed")
	return 0
}

func displayName(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

func inActions() bool {
	return os.Getenv("GITHUB_ACTIONS") == "true"
}
