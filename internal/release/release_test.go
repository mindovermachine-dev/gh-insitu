package release_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var insituBinary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "gh-insitu-release-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	insituBinary = filepath.Join(dir, "gh-insitu")
	cmd := exec.Command("go", "build", "-o", insituBinary, "./cmd/gh-insitu")
	cmd.Dir = filepath.Join("..", "..")
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build extension for release tests: %v\n%s", err, output)
		if removeErr := os.RemoveAll(dir); removeErr != nil {
			fmt.Fprintln(os.Stderr, removeErr)
		}
		os.Exit(1)
	}
	code := m.Run()
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.Exit(code)
}

func TestReleaseTagValidation(t *testing.T) {
	tests := []struct {
		name    string
		tag     string
		setup   string
		wantErr string
	}{
		{name: "stable", tag: "v1.2.3", setup: "tag"},
		{name: "prerelease", tag: "1.2.3-rc.1+build.2", setup: "tag"},
		{name: "invalid version", tag: "v01.2.3", setup: "tag", wantErr: "Invalid semantic version"},
		{name: "invalid prerelease", tag: "v1.2.3-rc.01", setup: "tag", wantErr: "Invalid semantic version"},
		{name: "missing tag", tag: "v1.2.3", wantErr: "Release tag does not exist"},
		{name: "wrong checkout", tag: "v1.2.3", setup: "wrong-checkout", wantErr: "Check out release tag"},
		{name: "not on main", tag: "v1.2.3", setup: "not-on-main", wantErr: "is not on origin/main"},
		{name: "dirty checkout", tag: "v1.2.3", setup: "dirty", wantErr: "Release checkout must be clean"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newRepository(t)
			switch tt.setup {
			case "tag":
				git(t, repo, "tag", tt.tag)
			case "wrong-checkout":
				git(t, repo, "tag", tt.tag)
				commitFile(t, repo, "next")
				git(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
			case "not-on-main":
				commitFile(t, repo, "next")
				git(t, repo, "tag", tt.tag)
			case "dirty":
				git(t, repo, "tag", tt.tag)
				writeFile(t, filepath.Join(repo, "untracked"), "change", 0o644)
			}
			output, err := runTask(t, repo, "validate-release-tag", "RELEASE_TAG="+tt.tag,
				"VERIFY_TAG_SIGNED=false", "VERIFY_COMMIT_SIGNED=false")
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("validation failed: %v\n%s", err, output)
				}
			} else if err == nil || !strings.Contains(output, tt.wantErr) {
				t.Fatalf("validation error = %v, output = %q; want %q", err, output, tt.wantErr)
			}
		})
	}
}

func TestReleaseValidationIgnoresParentGitEnvironment(t *testing.T) {
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("GIT_WORK_TREE", t.TempDir())
	t.Setenv("GIT_INDEX_FILE", filepath.Join(t.TempDir(), "index"))
	repo := newRepository(t)
	git(t, repo, "tag", "v1.2.3")
	if output, err := runTask(t, repo, "validate-release-tag", "RELEASE_TAG=v1.2.3",
		"VERIFY_TAG_SIGNED=false", "VERIFY_COMMIT_SIGNED=false"); err != nil {
		t.Fatalf("validation with inherited Git environment: %v\n%s", err, output)
	}
}

func TestReleaseTagValidationUsesGitHubVerification(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "-c", "user.name=Release Test", "-c", "user.email=release@example.invalid",
		"tag", "-a", "v1.2.3", "-m", "release")
	git(t, repo, "tag", "v1.2.4")
	stubDir := t.TempDir()
	writeFile(t, filepath.Join(stubDir, "gh"), `#!/bin/sh
test "$1" = api && test "$3" = --jq && test "$4" = .verification.verified || exit 2
case "$2" in
  "repos/{owner}/{repo}/git/tags/$(git rev-parse "refs/tags/$RELEASE_TAG")") result=$TAG_RESULT ;;
  "repos/{owner}/{repo}/git/commits/$(git rev-parse "refs/tags/$RELEASE_TAG^{commit}")") result=$COMMIT_RESULT ;;
  *) exit 2 ;;
esac
if [ "$result" = error ]; then
  echo "API unavailable" >&2
  exit 1
fi
printf '%s\n' "$result"
`, 0o755)
	for _, tt := range []struct {
		name         string
		tag          string
		tagResult    string
		commitResult string
		env          []string
		wantErr      string
	}{
		{name: "verified", tagResult: "true", commitResult: "true"},
		{name: "unverified tag", tagResult: "false", commitResult: "true", wantErr: "not verified"},
		{name: "unverified commit", tagResult: "true", commitResult: "false", wantErr: "not verified"},
		{name: "missing verification", tagResult: "null", commitResult: "true", wantErr: "not verified"},
		{name: "tag API failure", tagResult: "error", commitResult: "true", wantErr: "API unavailable"},
		{name: "commit API failure", tagResult: "true", commitResult: "error", wantErr: "API unavailable"},
		{name: "lightweight tag", tag: "v1.2.4", tagResult: "true", commitResult: "true", wantErr: "must be an annotated tag"},
		{name: "checks disabled", tag: "v1.2.4", tagResult: "error", commitResult: "error", env: []string{"VERIFY_TAG_SIGNED=false", "VERIFY_COMMIT_SIGNED=false"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tag := tt.tag
			if tag == "" {
				tag = "v1.2.3"
			}
			env := append([]string{
				"RELEASE_TAG=" + tag,
				"TAG_RESULT=" + tt.tagResult,
				"COMMIT_RESULT=" + tt.commitResult,
				"PATH=" + stubDir + string(os.PathListSeparator) + os.Getenv("PATH"),
				"VERIFY_TAG_SIGNED=true",
				"VERIFY_COMMIT_SIGNED=true",
			}, tt.env...)
			output, err := runTask(t, repo, "validate-release-tag", env...)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("validation failed: %v\n%s", err, output)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(output, tt.wantErr)) {
				t.Fatalf("validation error = %v, output = %q; want %q", err, output, tt.wantErr)
			}
		})
	}
}

func TestPublishReleaseFlagsAndAssets(t *testing.T) {
	tests := []struct {
		name     string
		tag      string
		wantFlag string
		missing  string
		wantErr  string
	}{
		{name: "stable", tag: "v1.2.3"},
		{name: "prerelease", tag: "v1.2.3-rc.1+build.2", wantFlag: "--prerelease"},
		{name: "build metadata", tag: "v1.2.3+build.2", wantFlag: "--draft"},
		{name: "missing Linux asset", tag: "v1.2.3", missing: "gh-insitu-linux-amd64", wantErr: "Missing release binary"},
		{name: "missing macOS asset", tag: "v1.2.3", missing: "gh-insitu-darwin-arm64", wantErr: "Missing release binary"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newRepository(t)
			git(t, repo, "tag", tt.tag)
			assets := []string{
				"gh-insitu-linux-amd64", "gh-insitu-linux-arm64",
				"gh-insitu-darwin-amd64", "gh-insitu-darwin-arm64",
			}
			for _, asset := range assets {
				if tt.missing == asset {
					continue
				}
				writeFile(t, filepath.Join(repo, "release", asset), "binary", 0o755)
			}
			stubDir := t.TempDir()
			capture := filepath.Join(stubDir, "release-args")
			writeFile(t, filepath.Join(stubDir, "gh"), `#!/bin/sh
case "$1" in
  tt) printf 'v1.0.0\n' ;;
  semver)
    while test "$#" -gt 0; do
      if test "$1" = --filename; then
        printf 'release notes\n' > "$2"
        break
      fi
      shift
    done
    ;;
  release) printf '%s\n' "$@" > "$GH_CAPTURE" ;;
  *) exit 1 ;;
esac
`, 0o755)
			output, err := runTask(t, repo, "publish-release-assets",
				"RELEASE_TAG="+tt.tag,
				"GH_CAPTURE="+capture,
				"PATH="+stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(output, tt.wantErr) {
					t.Fatalf("publish error = %v, output = %q; want %q", err, output, tt.wantErr)
				}
				if _, err := os.Stat(capture); !os.IsNotExist(err) {
					t.Fatalf("release command ran with a missing asset: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("publish failed: %v\n%s", err, output)
			}
			data, err := os.ReadFile(capture)
			if err != nil {
				t.Fatal(err)
			}
			args := "\n" + string(data)
			if strings.Contains(args, "windows") {
				t.Fatalf("release includes unsupported Windows asset: %s", args)
			}
			for _, expected := range []string{"release", "create", tt.tag, "--verify-tag", "--notes-file", "release/release-note.txt", "--title", "release/*"} {
				if !strings.Contains(args, "\n"+expected+"\n") {
					t.Errorf("release arguments missing %q: %s", expected, args)
				}
			}
			for _, flag := range []string{"--draft", "--prerelease"} {
				if got := strings.Contains(args, "\n"+flag+"\n"); got != (tt.wantFlag == flag) {
					t.Errorf("release flag %s present = %t, want %t", flag, got, tt.wantFlag == flag)
				}
			}
			version, err := os.ReadFile(filepath.Join(repo, "release", "version.txt"))
			if err != nil || !strings.Contains(string(version), "Tag: "+tt.tag+"\n") {
				t.Fatalf("version metadata = %q, error = %v", version, err)
			}
		})
	}
}

func TestReleaseBuildCreatesPlatformAssets(t *testing.T) {
	repo := newRepository(t)
	stubDir := t.TempDir()
	writeFile(t, filepath.Join(stubDir, "go"), `#!/bin/sh
test "$1" = build || exit 1
shift
while test "$#" -gt 0; do
  if test "$1" = -o; then
    shift
    printf '%s/%s' "$GOOS" "$GOARCH" > "$1"
    exit 0
  fi
  shift
done
exit 1
`, 0o755)
	output, err := runWave(t, repo, "release-build", "PATH="+stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err != nil {
		t.Fatalf("release build failed: %v\n%s", err, output)
	}
	for name, target := range map[string]string{
		"gh-insitu-linux-amd64":  "linux/amd64",
		"gh-insitu-linux-arm64":  "linux/arm64",
		"gh-insitu-darwin-amd64": "darwin/amd64",
		"gh-insitu-darwin-arm64": "darwin/arm64",
	} {
		data, err := os.ReadFile(filepath.Join(repo, "release", name))
		if err != nil || string(data) != target {
			t.Errorf("%s = %q, error = %v; want %q", name, data, err, target)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(repo, "release")); err != nil || len(entries) != 4 {
		t.Fatalf("release assets = %v, error = %v; want four supported binaries", entries, err)
	}
}

func newRepository(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git(t, repo, "init", "-b", "main")
	for _, name := range []string{
		"insitu.yml",
		"insitu.inventory.yml",
		"inventory/go/go.inventory.yml",
		"inventory/go/verify-tag.sh",
		"inventory/go/publish-release.sh",
	} {
		content, err := os.ReadFile(filepath.Join("..", "..", ".insitu", name))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(repo, ".insitu", name), string(content), 0o644)
	}
	writeFile(t, filepath.Join(repo, ".gitignore"), "/release/\n", 0o644)
	commitFile(t, repo, "initial")
	git(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	return repo
}

func commitFile(t *testing.T, repo, name string) {
	t.Helper()
	writeFile(t, filepath.Join(repo, name), name, 0o644)
	git(t, repo, "add", ".")
	git(t, repo, "-c", "user.name=Release Test", "-c", "user.email=release@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-m", name)
}

func git(t *testing.T, repo string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	cmd.Env = isolatedGitEnv()
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

func writeFile(t *testing.T, filename, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func runTask(t *testing.T, repo, task string, env ...string) (string, error) {
	t.Helper()
	return runInsitu(t, repo, "task", task, env...)
}

func runWave(t *testing.T, repo, wave string, env ...string) (string, error) {
	t.Helper()
	return runInsitu(t, repo, "wave", wave, env...)
}

func runInsitu(t *testing.T, repo, kind, id string, env ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(insituBinary, kind, id, "--verbose")
	cmd.Dir = repo
	cmd.Env = append(isolatedGitEnv(), "INSITU_BINARY="+insituBinary)
	cmd.Env = append(cmd.Env, env...)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func isolatedGitEnv() []string {
	env := make([]string, 0)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			env = append(env, entry)
		}
	}
	return append(env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GITHUB_ACTIONS=false")
}
