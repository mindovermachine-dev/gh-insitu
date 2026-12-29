package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	insitu "github.com/mindovermachine-dev/insitu-core"
	"golang.org/x/term"
)

type executionOptions struct {
	verbose     bool
	markPending bool
	appendOnly  bool
	describe    bool
	detailed    bool
	timeout     time.Duration
	dieOnError  *bool
}

func parseExecutionArgs(args []string, waves bool) ([]string, executionOptions, error) {
	var options executionOptions
	var names []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--verbose":
			options.verbose = true
		case "--append-only":
			options.appendOnly = true
		case "--describe":
			options.describe = true
		case "--detailed":
			options.detailed = true
		case "--mark-pending":
			if !waves {
				return nil, options, errors.New("--mark-pending is only valid for waves")
			}
			options.markPending = true
		case "--timeout":
			if waves || i+1 == len(args) {
				return nil, options, errors.New("--timeout requires a task and a duration")
			}
			i++
			value, err := time.ParseDuration(args[i])
			if err != nil || value <= 0 {
				return nil, options, errors.New("--timeout must be a positive duration")
			}
			options.timeout = value
		case "--die-on-error":
			if !waves {
				return nil, options, errors.New("--die-on-error is only valid for waves")
			}
			value := true
			options.dieOnError = &value
		default:
			if value, ok := strings.CutPrefix(arg, "--timeout="); ok {
				if waves {
					return nil, options, errors.New("--timeout is only valid for tasks")
				}
				duration, err := time.ParseDuration(value)
				if err != nil || duration <= 0 {
					return nil, options, errors.New("--timeout must be a positive duration")
				}
				options.timeout = duration
				continue
			}
			if value, ok := strings.CutPrefix(arg, "--die-on-error="); ok {
				if !waves {
					return nil, options, errors.New("--die-on-error is only valid for waves")
				}
				parsed, err := strconv.ParseBool(value)
				if err != nil {
					return nil, options, fmt.Errorf("invalid --die-on-error value %q", value)
				}
				options.dieOnError = &parsed
				continue
			}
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
	if options.detailed && !options.describe {
		return nil, options, errors.New("--detailed requires --describe")
	}
	if options.describe && (options.markPending || options.timeout != 0 || options.dieOnError != nil) {
		return nil, options, errors.New("--describe cannot be combined with execution overrides or --mark-pending")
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
	if options.describe {
		return describeProject(project, names, true, options.detailed, stdout, stderr)
	}
	warnIncomplete(stderr, project)
	tasks, err := project.SelectedTasks(names...)
	if err != nil {
		return reportError(stderr, err)
	}
	status, err := statusForEnvironment()
	if err != nil {
		return reportError(stderr, err)
	}
	if options.markPending {
		var failures []error
		for _, task := range tasks {
			if err := status.set(ctx, task, "pending"); err != nil {
				failures = append(failures, err)
			}
		}
		return reportError(stderr, errors.Join(failures...))
	}
	interactive := isInteractive(stdout) && !inActions() && !options.appendOnly
	options.verbose = options.verbose || (!isInteractive(stdout) || inActions())
	for _, name := range names {
		wave := project.Waves[name]
		fmt.Fprintf(stdout, "\n🔍 %s\n", displayName(wave.Name, wave.ID))
	}
	observer := newExecutionObserver(ctx, stdout, project.Tasks, status, options.verbose, interactive, tasks)
	var failures []error
	for _, name := range names {
		wave, ok := project.Waves[name]
		if !ok {
			return reportError(stderr, fmt.Errorf("unknown wave %q", name))
		}
		result := insitu.RunWavesWithOptions(ctx, project, observer, insitu.ExecutionOptions{DieOnError: options.dieOnError}, name)
		if result.Failed() {
			failures = append(failures, result.Error())
			die := project.Defaults.DieOnError
			if wave.DieOnError != nil {
				die = wave.DieOnError
			}
			if options.dieOnError != nil {
				die = options.dieOnError
			}
			if die == nil || *die {
				break
			}
		}
	}
	observer.finish()
	for _, failure := range failures {
		reportError(stderr, failure)
	}
	return reportSummary(stdout, len(failures) > 0)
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
	if options.describe {
		return describeProject(project, names, false, options.detailed, stdout, stderr)
	}
	warnIncomplete(stderr, project)
	task, err := project.ResolveTask(names[0])
	if err != nil {
		return reportError(stderr, err)
	}
	status, err := statusForEnvironment()
	if err != nil {
		return reportError(stderr, err)
	}
	interactive := isInteractive(stdout) && !inActions() && !options.appendOnly
	options.verbose = options.verbose || (!isInteractive(stdout) || inActions())
	observer := newExecutionObserver(ctx, stdout, project.Tasks, status, options.verbose, interactive, []insitu.Task{task})
	result := insitu.RunTaskWithOptions(ctx, project, names[0], observer, insitu.ExecutionOptions{Timeout: options.timeout})
	observer.finish()
	if result.Failed() {
		reportError(stderr, result.Error())
	}
	return reportSummary(stdout, result.Failed())
}

type executionObserver struct {
	mu       sync.Mutex
	ctx      context.Context
	stdout   io.Writer
	tasks    map[string]insitu.Task
	status   *commitStatus
	verbose  bool
	live     bool
	planned  []insitu.Task
	finished []insitu.TaskResult // in completion order
	started  time.Time
	lines    int
}

func isInteractive(writer io.Writer) bool {
	file, ok := writer.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

func newExecutionObserver(ctx context.Context, stdout io.Writer, tasks map[string]insitu.Task, status *commitStatus, verbose, live bool, planned []insitu.Task) *executionObserver {
	observer := &executionObserver{
		ctx: ctx, stdout: stdout, tasks: tasks, status: status,
		verbose: verbose, live: live, planned: planned, started: time.Now(),
	}
	observer.draw()
	return observer
}

func (o *executionObserver) clear() {
	if o.live && o.lines > 0 {
		fmt.Fprintf(o.stdout, "\x1b[%dA\x1b[J", o.lines)
		o.lines = 0
	}
}

func (o *executionObserver) draw() {
	if !o.live {
		return
	}
	done := make(map[string]bool, len(o.finished))
	for _, result := range o.finished {
		o.printResult(result)
		done[result.Task] = true
	}
	o.lines = len(o.finished) + 1
	for _, task := range o.planned {
		if !done[task.ID] {
			fmt.Fprintf(o.stdout, "   … %s\n", displayName(task.Name, task.ID))
			o.lines++
		}
	}
	fmt.Fprintf(o.stdout, "   elapsed %.1fs\n", time.Since(o.started).Seconds())
}

func resultIcon(result insitu.TaskResult) string {
	if result.Err != nil {
		return "❌"
	}
	return "✅"
}

func (o *executionObserver) printResult(result insitu.TaskResult) {
	task := o.tasks[result.Task]
	fmt.Fprintf(o.stdout, "   %s %s (%.1fs)\n", resultIcon(result), displayName(task.Name, task.ID), result.Duration.Seconds())
}

// showsOutput reports whether the output of a finished task is printed.
func (o *executionObserver) showsOutput(result insitu.TaskResult) bool {
	return result.Err != nil || (result.Output != "" && (o.verbose || o.tasks[result.Task].Verbose))
}

func (o *executionObserver) printOutput(output string) {
	if output == "" {
		output = "(no output)"
	}
	fmt.Fprintln(o.stdout, strings.TrimSuffix(output, "\n"))
}

// finish redraws the live list and then prints the collected output below it,
// where later redraws cannot erase it.
func (o *executionObserver) finish() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.live {
		return
	}
	o.clear()
	o.draw()
	for _, result := range o.finished {
		if o.showsOutput(result) {
			task := o.tasks[result.Task]
			fmt.Fprintf(o.stdout, "\n%s %s:\n", resultIcon(result), displayName(task.Name, task.ID))
			o.printOutput(result.Output)
		}
	}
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
	o.clear()
	o.finished = append(o.finished, result)
	if o.live {
		o.draw()
	} else {
		o.printResult(result)
		if o.showsOutput(result) {
			fmt.Fprintln(o.stdout)
			o.printOutput(result.Output)
		}
	}
	if o.status != nil {
		state := "success"
		if result.Err != nil {
			state = "failure"
		}
		return o.status.set(o.ctx, o.tasks[result.Task], state)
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
