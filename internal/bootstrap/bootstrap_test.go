package bootstrap_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBootstrapSelectsTheCorrectExtension(t *testing.T) {
	tests := []struct {
		name        string
		installed   string
		listFailure bool
		installFail bool
		wantInstall bool
		wantWave    bool
		wantError   string
	}{
		{name: "missing", wantInstall: true, wantWave: true},
		{name: "already installed", installed: "mindovermachine-dev/gh-insitu", wantWave: true},
		{name: "local build installed", installed: "local", wantWave: true},
		{name: "legacy installed", installed: "devx-cafe/gh-insitu", wantError: "gh ext remove insitu"},
		{name: "list fails", listFailure: true, wantError: "Unable to list"},
		{name: "install fails", installFail: true, wantInstall: true, wantError: "install failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "calls")
			gh := filepath.Join(dir, "gh")
			script := `#!/bin/sh
case "$1 $2" in
  "extension list")
    if [ "$LIST_FAIL" = 1 ]; then exit 1; fi
    if [ "$INSTALLED" = local ]; then printf 'gh insitu\t\t\n'
    elif [ -n "$INSTALLED" ]; then printf 'gh insitu\t%s\tversion\n' "$INSTALLED"; fi
    ;;
  "extension install")
    printf '%s\n' "$*" >> "$CALLS"
    if [ "$INSTALL_FAIL" = 1 ]; then echo 'install failed' >&2; exit 1; fi
    ;;
  "insitu fetch"|"insitu wave") printf '%s\n' "$*" >> "$CALLS" ;;
  *) echo "unexpected gh command: $*" >&2; exit 1 ;;
esac
`
			if err := os.WriteFile(gh, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "scripts/bootstrap.sh")
			cmd.Dir = filepath.Join("..", "..")
			cmd.Env = append(os.Environ(),
				"PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"CALLS="+log,
				"INSTALLED="+tt.installed,
				"LIST_FAIL="+boolFlag(tt.listFailure),
				"INSTALL_FAIL="+boolFlag(tt.installFail))
			output, err := cmd.CombinedOutput()
			if tt.wantError == "" && err != nil {
				t.Fatalf("bootstrap failed: %v\n%s", err, output)
			}
			if tt.wantError != "" && (err == nil || !strings.Contains(string(output), tt.wantError)) {
				t.Fatalf("bootstrap error = %v, output = %q; want %q", err, output, tt.wantError)
			}
			calls, readErr := os.ReadFile(log)
			if readErr != nil && !os.IsNotExist(readErr) {
				t.Fatal(readErr)
			}
			install := "extension install mindovermachine-dev/gh-insitu\n"
			wave := "insitu fetch\ninsitu wave prep-runner\n"
			if strings.Contains(string(calls), install) != tt.wantInstall ||
				strings.Contains(string(calls), wave) != tt.wantWave {
				t.Fatalf("gh calls = %q, want install = %t, wave = %t", calls, tt.wantInstall, tt.wantWave)
			}
		})
	}
}

func boolFlag(value bool) string {
	if value {
		return "1"
	}
	return "0"
}
