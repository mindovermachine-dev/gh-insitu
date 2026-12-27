package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	insitu "github.com/mindovermachine-dev/insitu-core"
)

var githubRepository = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
var githubCommit = regexp.MustCompile(`^[a-fA-F0-9]{40}$`)

type commitStatus struct {
	repository string
	sha        string
}

func statusForEnvironment() (*commitStatus, error) {
	if !inActions() {
		return nil, nil
	}
	repository := os.Getenv("GITHUB_REPOSITORY")
	sha := os.Getenv("GITHUB_SHA")
	if !githubRepository.MatchString(repository) || !githubCommit.MatchString(sha) {
		return nil, fmt.Errorf("GitHub Actions requires valid GITHUB_REPOSITORY and GITHUB_SHA for task statuses")
	}
	return &commitStatus{repository: repository, sha: sha}, nil
}

func (s *commitStatus) set(ctx context.Context, task insitu.Task, state string) error {
	description := displayName(task.Name, task.ID) + " check "
	switch state {
	case "pending":
		description += "pending"
	case "success":
		description += "passed"
	case "failure":
		description += "failed"
	default:
		return fmt.Errorf("invalid task status %q", state)
	}
	if runes := []rune(description); len(runes) > 140 {
		description = string(runes[:140])
	}
	endpoint := "repos/" + s.repository + "/statuses/" + s.sha
	command := exec.CommandContext(ctx, "gh", "api", "--method", "POST", endpoint,
		"-f", "state="+state, "-f", "context="+task.ID, "-f", "description="+description)
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("set %s status for task %q: %w: %s", state, task.ID, err, strings.TrimSpace(string(output)))
	}
	return nil
}
