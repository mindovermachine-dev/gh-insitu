package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	insitu "github.com/mindovermachine-dev/insitu-core"
)

func TestRunExecutesNamedWaveAndTask(t *testing.T) {
	dir := project(t, `waves:
  - id: selected
    entries:
      - id: wave-task
  - id: later
    entries:
      - id: later-task
`, `inventory:
  - id: wave-task
    command: printf wave-output
  - id: later-task
    command: printf later-output
  - id: standalone
    command: printf task-output
`)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"wave", "selected", "later", "--verbose"}, &stdout, &stderr, dir, nil); code != 0 {
		t.Fatalf("wave exit code = %d, stderr = %q", code, stderr.String())
	}
	if got := stdout.String(); !strings.Contains(got, "\n\nwave-output") || !strings.Contains(got, "\n\nlater-output") || strings.Index(got, "wave-output") > strings.Index(got, "later-output") {
		t.Fatalf("wave output = %q, want selected waves in supplied order", got)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"task", "standalone", "--verbose"}, &stdout, &stderr, dir, nil); code != 0 {
		t.Fatalf("task exit code = %d, stderr = %q", code, stderr.String())
	}
	if got := stdout.String(); !strings.Contains(got, "\n\ntask-output") {
		t.Fatalf("task output = %q, want task-output", got)
	}
}

func TestRunReturnsNonzeroForConfigurationAndExecutionFailures(t *testing.T) {
	dir := project(t, "waves: []\n", `inventory:
  - id: broken
    command: exit 7
`)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"wave", "missing"}, &stdout, &stderr, dir, nil); code == 0 {
		t.Fatal("unknown wave succeeded")
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"task", "broken"}, &stdout, &stderr, dir, nil); code == 0 {
		t.Fatal("failing task succeeded")
	}
	if !strings.Contains(stderr.String(), `task "broken" command "exit 7" failed`) {
		t.Fatalf("execution error missing task context: %q", stderr.String())
	}
}

func TestOfflineListAndDescribe(t *testing.T) {
	dir := project(t, `waves:
  - id: child
    name: Child
    entries:
      - id: local
        timeout: 1s
  - id: checks
    name: Checks
    entries:
      - id: child
`, `inventory:
  - "@@owner/repo extra"
  - id: local
    name: Local task
    command: touch ran
    timeout: 2s
`)
	provider := &testProvider{}
	statuses := fakeGitHub(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"list", "--waves", "--tasks"}, &stdout, &stderr, dir, provider); code != 0 {
		t.Fatalf("list: code=%d stderr=%q", code, stderr.String())
	}
	if got := stdout.String(); !strings.Contains(got, "task local\tLocal task") ||
		strings.Index(got, "task local") > strings.Index(got, "wave child") || !strings.Contains(stderr.String(), "incomplete") {
		t.Fatalf("list output=%q warnings=%q", got, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"wave", "checks", "--describe", "--detailed"}, &stdout, &stderr, dir, provider); code != 0 {
		t.Fatalf("describe: code=%d stderr=%q", code, stderr.String())
	}
	for _, expected := range []string{"wave checks", "wave child", "task local", "command: touch ran", "timeout=1s", "source:", "Manifest imports:", "Locked imports:"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("description missing %q: %q", expected, stdout.String())
		}
	}
	if provider.fetches != 0 || provider.resolves != 0 {
		t.Fatalf("inspection contacted provider: %d/%d", provider.fetches, provider.resolves)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
		t.Fatalf("description executed task: %v", err)
	}
	if _, err := os.Stat(statuses); !os.IsNotExist(err) {
		t.Fatalf("description posted statuses: %v", err)
	}
}

func TestRetiredCommandsAndDescriptionArguments(t *testing.T) {
	dir := project(t, "waves: []\n", "inventory:\n  - id: task\n    command: true\n")
	for _, args := range [][]string{{"run", "checks"}, {"task", "task", "--detailed"}, {"task", "task", "--die-on-error"}, {"wave", "checks", "--timeout=1s"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr, dir, nil); code == 0 {
			t.Errorf("%v unexpectedly succeeded", args)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"task", "--help"}, &stdout, &stderr, dir, nil); code != 0 || strings.Contains(stdout.String(), "gh insitu wave") || !strings.Contains(stdout.String(), "--timeout") {
		t.Fatalf("task help: code=%d stdout=%q", code, stdout.String())
	}
}

func TestSyncWithoutLockSuggestsFetch(t *testing.T) {
	dir := project(t, "waves: []\n", "inventory: []\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"fetch", "--sync"}, &stdout, &stderr, dir, nil); code == 0 || !strings.Contains(stderr.String(), "run gh insitu fetch") {
		t.Fatalf("sync without lock: code=%d stderr=%q", code, stderr.String())
	}
}

func TestRefreshSyncAndOfflineCache(t *testing.T) {
	dir := project(t, "waves: []\n", `inventory:
  - "@@owner/repo jobs"
`)
	commandMarker := filepath.Join(dir, "command-ran")
	provider := &testProvider{folder: insitu.RemoteFolder{
		"insitu.inventory.yml": {Content: []byte("inventory:\n  - id: cached\n    command: printf cached; touch " + commandMarker + "\n")},
	}}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"fetch"}, &stdout, &stderr, dir, provider); code != 0 {
		t.Fatalf("refresh exit code = %d, stderr = %q", code, stderr.String())
	}
	if provider.resolves != 1 || provider.fetches != 1 {
		t.Fatalf("refresh calls = resolve:%d fetch:%d", provider.resolves, provider.fetches)
	}
	if _, err := os.Stat(commandMarker); !os.IsNotExist(err) {
		t.Fatalf("refresh executed imported command, stat error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "insitu.inventory.lock")); err != nil {
		t.Fatalf("refresh did not write lock: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"fetch", "--sync"}, &stdout, &stderr, dir, provider); code != 0 {
		t.Fatalf("sync exit code = %d, stderr = %q", code, stderr.String())
	}
	if provider.resolves != 1 || provider.fetches != 2 {
		t.Fatalf("sync did not restore locked content: resolve:%d fetch:%d", provider.resolves, provider.fetches)
	}
	if _, err := os.Stat(commandMarker); !os.IsNotExist(err) {
		t.Fatalf("sync executed imported command, stat error = %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"task", "cached", "--verbose"}, &stdout, &stderr, dir, nil); code != 0 {
		t.Fatalf("offline task exit code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "\n\ncached") {
		t.Fatalf("offline task output = %q", stdout.String())
	}
	if _, err := os.Stat(commandMarker); err != nil {
		t.Fatalf("task did not execute imported command: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "insitu.inventory.yml"), []byte("inventory:\n  - \"@@owner/repo other\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"fetch", "--sync"}, &stdout, &stderr, dir, provider); code != 0 {
		t.Fatalf("sync did not honor lock despite changed manifest: %q", stderr.String())
	}
}

func TestImportedFolderRunsOfflineFromCacheAndProjectTaskUsesProjectDir(t *testing.T) {
	dir := project(t, "waves: []\n", `inventory:
  - id: project-cwd
    command: pwd
  - "@@owner/repo jobs"
`)
	provider := &testProvider{folder: insitu.RemoteFolder{
		"insitu.inventory.yml": {Content: []byte("inventory:\n  - id: cached\n    command: ?/scripts/run.sh\n")},
		"payload.txt":          {Content: []byte("offline payload\n")},
		"scripts/run.sh":       {Content: []byte("#!/bin/sh\npwd; cat \"$(dirname \"$0\")/../payload.txt\"\n"), Executable: true},
	}}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"fetch"}, &stdout, &stderr, dir, provider); code != 0 {
		t.Fatalf("refresh exit code = %d, stderr = %q", code, stderr.String())
	}
	if provider.resolves != 1 || provider.fetches != 1 {
		t.Fatalf("refresh calls = resolve:%d fetch:%d", provider.resolves, provider.fetches)
	}

	cacheDirs, err := filepath.Glob(filepath.Join(dir, ".insitu.cache", "test", "owner", "repo", "jobs"))
	if err != nil || len(cacheDirs) != 1 {
		t.Fatalf("cached folder paths = %v, error = %v", cacheDirs, err)
	}
	lockPath := filepath.Join(dir, "insitu.inventory.lock")
	lockBeforeSync, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(cacheDirs[0]); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"fetch", "--sync"}, &stdout, &stderr, dir, provider); code != 0 {
		t.Fatalf("sync exit code = %d, stderr = %q", code, stderr.String())
	}
	if provider.resolves != 1 || provider.fetches != 2 {
		t.Fatalf("sync calls = resolve:%d fetch:%d, want locked refetch without resolution", provider.resolves, provider.fetches)
	}
	lockAfterSync, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(lockAfterSync) != string(lockBeforeSync) {
		t.Fatal("sync changed the remote lock")
	}
	cacheDirs, err = filepath.Glob(filepath.Join(dir, ".insitu.cache", "test", "owner", "repo", "jobs"))
	if err != nil || len(cacheDirs) != 1 {
		t.Fatalf("synced folder paths = %v, error = %v", cacheDirs, err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"task", "project-cwd", "--verbose"}, &stdout, &stderr, dir, nil); code != 0 {
		t.Fatalf("project task exit code = %d, stderr = %q", code, stderr.String())
	}
	if got := stdout.String(); !strings.Contains(got, "\n\n"+dir+"\n") {
		t.Fatalf("project task cwd = %q, want project directory %q", got, dir)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"task", "cached", "--verbose"}, &stdout, &stderr, dir, nil); code != 0 {
		t.Fatalf("offline imported task exit code = %d, stderr = %q", code, stderr.String())
	}
	want := dir + "\noffline payload\n"
	if got := stdout.String(); !strings.Contains(got, "\n\n"+want) {
		t.Fatalf("offline imported task output = %q, want project-directory output %q", got, want)
	}
	if provider.resolves != 1 || provider.fetches != 2 {
		t.Fatalf("provider calls after offline execution = resolve:%d fetch:%d", provider.resolves, provider.fetches)
	}
}

func TestRefreshRejectsMalformedRemoteInventoryWithoutWritingLock(t *testing.T) {
	dir := project(t, "waves: []\n", `inventory:
  - "@@owner/repo jobs"
`)
	provider := &testProvider{folder: insitu.RemoteFolder{
		"insitu.inventory.yml": {Content: []byte("not: [valid")},
	}}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"fetch"}, &stdout, &stderr, dir, provider); code == 0 {
		t.Fatal("refresh accepted malformed inventory content")
	}
	if _, err := os.Stat(filepath.Join(dir, "insitu.inventory.lock")); !os.IsNotExist(err) {
		t.Fatalf("malformed refresh left lock file, stat error = %v", err)
	}
}

func TestHelpAndArgumentErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"help"}, &stdout, &stderr, ".", nil); code != 0 || !strings.Contains(stdout.String(), "gh insitu wave") {
		t.Fatalf("help result: code=%d stdout=%q", code, stdout.String())
	}
	stdout.Reset()
	if code := run([]string{"task", "--help"}, &stdout, &stderr, ".", nil); code != 0 || !strings.Contains(stdout.String(), "gh insitu task") {
		t.Fatalf("task help result: code=%d stdout=%q", code, stdout.String())
	}
	stdout.Reset()
	if code := run([]string{"fetch", "--unknown"}, &stdout, &stderr, ".", nil); code == 0 {
		t.Fatal("invalid fetch argument succeeded")
	}
}

type testProvider struct {
	folder   insitu.RemoteFolder
	resolves int
	fetches  int
}

func (p *testProvider) ResolveRemote(_ context.Context, requested string) (insitu.RemoteLocation, error) {
	p.resolves++
	return insitu.RemoteLocation{
		ProviderIdentity:  "test",
		InventoryIdentity: strings.Replace(strings.TrimPrefix(requested, "@@"), " ", ":", 1),
		Folder:            "jobs",
		Revision:          "immutable-revision",
	}, nil
}

func (p *testProvider) FetchRemote(_ context.Context, _ insitu.RemoteLocation) (insitu.RemoteFolder, error) {
	p.fetches++
	return p.folder, nil
}

func TestInsituControlFilesShareTheInvocationDirectory(t *testing.T) {
	dir := project(t, "waves: []\n", "inventory:\n  - id: local\n    command: printf wrong-root-inventory\n")
	controlDir := filepath.Join(dir, ".insitu")
	if err := os.Mkdir(controlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := "waves:\n  - id: setup\n    entries:\n      - id: local\n      - id: remote\n        needs: [local]\n"
	inventory := "inventory:\n  - \"@@owner/repo jobs\"\n  - id: local\n    command: cat project-data\n"
	for name, content := range map[string]string{
		filepath.Join(controlDir, "insitu.yml"):           config,
		filepath.Join(controlDir, "insitu.inventory.yml"): inventory,
		filepath.Join(dir, "project-data"):                "project-",
	} {
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	provider := &testProvider{folder: insitu.RemoteFolder{
		"inventory.yml": {Content: []byte("inventory:\n  - id: remote\n    command: ?/run\n")},
		"run":           {Content: []byte("#!/bin/sh\ncat \"$(dirname \"$0\")/remote-data\"\n"), Executable: true},
		"remote-data":   {Content: []byte("remote")},
	}}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"fetch"}, &stdout, &stderr, dir, provider); code != 0 {
		t.Fatalf("fetch exit code = %d, stderr = %q", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(controlDir, "insitu.inventory.lock")); err != nil {
		t.Fatalf("lock not created in control directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "insitu.inventory.lock")); !os.IsNotExist(err) {
		t.Fatalf("unexpected root lock: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"fetch", "--sync"}, &stdout, &stderr, dir, provider); code != 0 {
		t.Fatalf("sync exit code = %d, stderr = %q", code, stderr.String())
	}
	for _, test := range []struct {
		args []string
		want []string
	}{
		{[]string{"task", "local", "--verbose"}, []string{"project-"}},
		{[]string{"task", "remote", "--verbose"}, []string{"remote"}},
		{[]string{"wave", "setup", "--verbose"}, []string{"project-", "remote"}},
	} {
		stdout.Reset()
		stderr.Reset()
		if code := run(test.args, &stdout, &stderr, dir, nil); code != 0 {
			t.Fatalf("%v exit code = %d, stderr = %q", test.args, code, stderr.String())
		}
		for _, want := range test.want {
			if !strings.Contains(stdout.String(), "\n\n"+want) {
				t.Fatalf("%v output = %q, missing %q", test.args, stdout.String(), want)
			}
		}
	}
}

func TestInsituIncompleteConfigDoesNotFallBackToRoot(t *testing.T) {
	dir := project(t, "waves: []\n", "inventory:\n  - id: local\n    command: printf root\n")
	controlDir := filepath.Join(dir, ".insitu")
	if err := os.Mkdir(controlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"task", "local", "--verbose"}, &stdout, &stderr, dir, nil); code != 0 || !strings.Contains(stdout.String(), "\n\nroot") {
		t.Fatalf("unrelated directory prevented root fallback: code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	if err := os.WriteFile(filepath.Join(controlDir, "insitu.yml"), []byte("waves: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"task", "local"}, &stdout, &stderr, dir, nil); code == 0 || !strings.Contains(stderr.String(), "insitu.inventory.yml") {
		t.Fatalf("incomplete .insitu configuration: code = %d, stderr = %q", code, stderr.String())
	}
}

func project(t *testing.T, config, inventory string) string {
	t.Helper()
	t.Setenv("GITHUB_ACTIONS", "false")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "insitu.yml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "insitu.inventory.yml"), []byte(inventory), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}
