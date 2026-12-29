package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	insitu "github.com/mindovermachine-dev/insitu-core"
)

func TestWaveReportsLocalResults(t *testing.T) {
	dir := project(t, `waves:
  - id: checks
    name: Quality gate
    entries:
      - id: check
`, `inventory:
  - id: check
    name: Passing task
    command: echo task-output; echo run >> runs
`)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"wave", "checks"}, &stdout, &stderr, dir, nil); code != 0 {
		t.Fatalf("wave exit = %d, stderr = %q", code, stderr.String())
	}
	if got := stdout.String(); !strings.Contains(got, "Quality gate") ||
		!strings.Contains(got, "Passing task") || !strings.Contains(got, "All checks passed") ||
		!strings.Contains(got, "task-output") {
		t.Fatalf("wave output = %q", got)
	}
	runs, err := os.ReadFile(filepath.Join(dir, "runs"))
	if err != nil || string(runs) != "run\n" {
		t.Fatalf("task runs = %q, err = %v", runs, err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"wave", "checks", "--mark-pending"}, &stdout, &stderr, dir, nil); code == 0 ||
		!strings.Contains(stderr.String(), "only valid inside a GitHub Actions workflow") {
		t.Fatalf("pending outside Actions: exit = %d, stderr = %q", code, stderr.String())
	}
}

func TestMarkPendingDoesNotExecuteTasks(t *testing.T) {
	dir := project(t, `waves:
  - id: child
    entries:
      - id: first
  - id: checks
    entries:
      - id: child
      - id: second
`, `inventory:
  - id: first
    name: First task
    command: touch first-ran
  - id: second
    name: Second task
    command: touch second-ran
`)
	statuses := fakeGitHub(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"wave", "--mark-pending", "checks"}, &stdout, &stderr, dir, nil); code != 0 {
		t.Fatalf("mark pending exit = %d, stderr = %q", code, stderr.String())
	}
	lines := readStatuses(t, statuses)
	if len(lines) != 2 || !strings.Contains(lines[0], "state=pending -f context=first") ||
		!strings.Contains(lines[1], "state=pending -f context=second") {
		t.Fatalf("pending statuses = %v", lines)
	}
	for _, name := range []string{"first-ran", "second-ran"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s was executed: %v", name, err)
		}
	}
}

func TestMarkPendingRejectsUnknownWavesBeforePosting(t *testing.T) {
	dir := project(t, `waves:
  - id: checks
    entries:
      - id: task
`, "inventory:\n  - id: task\n    command: true\n")
	statuses := fakeGitHub(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"wave", "checks", "missing", "--mark-pending"}, &stdout, &stderr, dir, nil); code == 0 ||
		!strings.Contains(stderr.String(), `unknown wave "missing"`) {
		t.Fatalf("unknown wave: exit = %d, stderr = %q", code, stderr.String())
	}
	if _, err := os.Stat(statuses); !os.IsNotExist(err) {
		t.Fatalf("posted partial statuses: %v", err)
	}
}

func TestActionsReportsEachTaskAndShowsOutput(t *testing.T) {
	dir := project(t, `defaults:
  parallel: false
  die-on-error: false
waves:
  - id: checks
    entries:
      - id: passing
      - id: failing
`, `inventory:
  - id: passing
    command: echo visible-output
  - id: failing
    command: echo failure-output; exit 7
`)
	statuses := fakeGitHub(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"wave", "checks"}, &stdout, &stderr, dir, nil); code == 0 {
		t.Fatal("failing task returned success")
	}
	if got := stdout.String(); !strings.Contains(got, "visible-output") ||
		!strings.Contains(got, "failure-output") || !strings.Contains(got, "Some checks failed") {
		t.Fatalf("Actions output = %q", got)
	}
	lines := readStatuses(t, statuses)
	want := []string{
		"state=pending -f context=passing",
		"state=success -f context=passing",
		"state=pending -f context=failing",
		"state=failure -f context=failing",
	}
	if len(lines) != len(want) {
		t.Fatalf("statuses = %v, want %d", lines, len(want))
	}
	for i, value := range want {
		if !strings.Contains(lines[i], value) {
			t.Fatalf("status %d = %q, want %q", i, lines[i], value)
		}
	}
}

func TestActionsStatusIsReportedBeforeTaskFinishes(t *testing.T) {
	dir := project(t, `waves:
  - id: checks
    entries:
      - id: slow
`, `inventory:
  - id: slow
    command: while [ ! -f release ]; do sleep 0.01; done
`)
	statuses := fakeGitHub(t)
	t.Cleanup(func() {
		if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o644); err != nil {
			t.Errorf("release blocked task: %v", err)
		}
	})
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- run([]string{"wave", "checks"}, &stdout, &stderr, dir, nil) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(statuses)
		if err == nil && strings.Contains(string(data), "state=pending -f context=slow") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pending status was not reported while the task was running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case code := <-done:
		t.Fatalf("task finished before release: exit = %d", code)
	default:
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("wave exit = %d, stderr = %q", code, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wave did not finish")
	}
	lines := readStatuses(t, statuses)
	if len(lines) != 2 || !strings.Contains(lines[1], "state=success -f context=slow") {
		t.Fatalf("statuses = %v", lines)
	}
}

func TestActionsStatusFailureStopsTask(t *testing.T) {
	dir := project(t, "waves: []\n", "inventory:\n  - id: task\n    command: touch ran\n")
	fakeGitHub(t)
	t.Setenv("FAIL_STATUS", "1")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"task", "task"}, &stdout, &stderr, dir, nil); code == 0 ||
		!strings.Contains(stderr.String(), "status denied") {
		t.Fatalf("status failure: exit = %d, stderr = %q", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
		t.Fatalf("task ran despite status failure: %v", err)
	}
}

func TestActionsRequiresCommitIdentity(t *testing.T) {
	dir := project(t, "waves: []\n", "inventory:\n  - id: task\n    command: touch ran\n")
	fakeGitHub(t)
	t.Setenv("GITHUB_SHA", "")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"task", "task"}, &stdout, &stderr, dir, nil); code == 0 ||
		!strings.Contains(stderr.String(), "GITHUB_REPOSITORY and GITHUB_SHA") {
		t.Fatalf("missing commit identity: exit = %d, stderr = %q", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
		t.Fatalf("task ran without commit identity: %v", err)
	}
}

func fakeGitHub(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "gh")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$STATUS_CAPTURE"
if [ "$FAIL_STATUS" = 1 ]; then
  echo 'status denied' >&2
  exit 1
fi
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	capture := filepath.Join(dir, "statuses")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_REPOSITORY", "owner/repo")
	t.Setenv("GITHUB_SHA", strings.Repeat("a", 40))
	t.Setenv("STATUS_CAPTURE", capture)
	t.Setenv("FAIL_STATUS", "")
	return capture
}

func readStatuses(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestMarkPendingAttemptsEveryStatusOnFailure(t *testing.T) {
	dir := project(t, "waves:\n  - id: checks\n    entries:\n      - id: first\n      - id: second\n",
		"inventory:\n  - id: first\n    command: true\n  - id: second\n    command: true\n")
	statuses := fakeGitHub(t)
	t.Setenv("FAIL_STATUS", "1")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"wave", "checks", "--mark-pending"}, &stdout, &stderr, dir, nil); code == 0 {
		t.Fatal("failed statuses returned success")
	}
	if lines := readStatuses(t, statuses); len(lines) != 2 || !strings.Contains(stderr.String(), "first") || !strings.Contains(stderr.String(), "second") {
		t.Fatalf("status attempts = %v; errors = %q", lines, stderr.String())
	}
}

func TestMarkPendingRejectsUnresolvedSelection(t *testing.T) {
	dir := project(t, "waves:\n  - id: checks\n    entries:\n      - id: local\n      - id: remote\n",
		"inventory:\n  - \"@@owner/repo jobs\"\n  - id: local\n    command: true\n")
	statuses := fakeGitHub(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"wave", "checks", "--mark-pending"}, &stdout, &stderr, dir, nil); code == 0 {
		t.Fatal("unresolved selection returned success")
	}
	if _, err := os.Stat(statuses); !os.IsNotExist(err) {
		t.Fatalf("posted partial statuses: %v", err)
	}
}

func TestExecutionOverridesAndCombinedOutput(t *testing.T) {
	dir := project(t, "waves:\n  - id: checks\n    parallel: false\n    entries:\n      - id: fail\n      - id: output\n",
		"inventory:\n  - id: fail\n    command: exit 1\n    die-on-error: true\n  - id: output\n    command: \"printf a; printf b >&2; printf c\"\n  - id: slow\n    command: sleep 2\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"wave", "checks", "--die-on-error=false"}, &stdout, &stderr, dir, nil); code == 0 || !strings.Contains(stdout.String(), "abc") {
		t.Fatalf("forced continuation: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"task", "slow", "--timeout=20ms"}, &stdout, &stderr, dir, nil); code == 0 || !strings.Contains(stderr.String(), "timed out") {
		t.Fatalf("timeout: code=%d stderr=%q", code, stderr.String())
	}
}

func TestLiveProgressKeepsCompletionOrderAndPrintsFailuresLast(t *testing.T) {
	var stdout bytes.Buffer
	planned := []insitu.Task{{ID: "slow", Name: "Slow"}, {ID: "fast", Name: "Fast"}, {ID: "silent", Name: "Silent"}}
	tasks := map[string]insitu.Task{"slow": planned[0], "fast": planned[1], "silent": planned[2]}
	observer := newExecutionObserver(context.Background(), &stdout, tasks, nil, false, true, planned)
	for _, result := range []insitu.TaskResult{
		{Task: "fast", Output: "diagnostic\n", Err: errors.New("failed"), Duration: 100 * time.Millisecond},
		{Task: "silent", Err: errors.New("failed")},
		{Task: "slow", Output: "hidden", Duration: time.Second},
	} {
		if err := observer.TaskFinished(result); err != nil {
			t.Fatal(err)
		}
	}
	observer.finish()
	got := stdout.String()
	final := got[strings.LastIndex(got, "\x1b[J"):]
	want := []string{"❌ Fast (0.1s)", "❌ Silent", "✅ Slow (1.0s)", "elapsed", "❌ Fast:\ndiagnostic\n", "❌ Silent:\n(no output)"}
	position := 0
	for _, part := range want {
		next := strings.Index(final[position:], part)
		if next < 0 {
			t.Fatalf("missing or misplaced %q in %q", part, final)
		}
		position += next + len(part)
	}
	if strings.Contains(got, "hidden") || strings.Count(got, "diagnostic") != 1 {
		t.Fatalf("live output = %q", got)
	}
}

func TestAppendOnlyOutputShowsFailedAndVerboseTasks(t *testing.T) {
	dir := project(t, "waves:\n  - id: checks\n    parallel: false\n    die-on-error: false\n    entries:\n      - id: quiet\n      - id: loud\n      - id: broken\n",
		"inventory:\n  - id: quiet\n    command: printf quiet-%s output\n  - id: loud\n    command: printf loud-%s output\n    verbose: true\n  - id: broken\n    command: printf broken-%s output; false\n")
	loaded, err := loadProject(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	observer := newExecutionObserver(context.Background(), &stdout, loaded.Tasks, nil, false, false, nil)
	insitu.RunWavesWithObserver(context.Background(), loaded, observer, "checks")
	observer.finish()
	got := stdout.String()
	if strings.Contains(got, "quiet-output") || !strings.Contains(got, "loud-output") || !strings.Contains(got, "broken-output") {
		t.Fatalf("append-only output = %q", got)
	}
}
