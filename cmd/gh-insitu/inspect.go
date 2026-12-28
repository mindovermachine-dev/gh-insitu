package main

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	insitu "github.com/mindovermachine-dev/insitu-core"
)

func warnIncomplete(stderr io.Writer, project *insitu.Project) {
	for _, issue := range project.Incomplete {
		fmt.Fprintf(stderr, "warning: incomplete inventory: %s; run fetch or fetch --sync\n", issue)
	}
}

func listProject(ctx context.Context, args []string, stdout, stderr io.Writer, dir string, provider insitu.RemoteProvider) int {
	tasks, waves := false, false
	for _, arg := range args {
		switch arg {
		case "--tasks":
			tasks = true
		case "--waves":
			waves = true
		default:
			return reportError(stderr, fmt.Errorf("unknown option %q", arg))
		}
	}
	if !tasks && !waves {
		waves = true
	}
	project, err := loadProject(ctx, dir, provider)
	if err != nil {
		return reportError(stderr, err)
	}
	warnIncomplete(stderr, project)
	if tasks {
		ids := make([]string, 0, len(project.Tasks))
		for id := range project.Tasks {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			task, err := project.ResolveTask(id)
			if err != nil {
				fmt.Fprintf(stdout, "task %s (unavailable)\n", id)
			} else {
				fmt.Fprintf(stdout, "task %s\t%s\n", id, task.Name)
			}
		}
	}
	if waves {
		for _, wave := range project.Config.Waves {
			fmt.Fprintf(stdout, "wave %s\t%s\n", wave.ID, wave.Name)
		}
	}
	return 0
}

func describeProject(project *insitu.Project, names []string, waves, detailed bool, stdout, stderr io.Writer) int {
	warnIncomplete(stderr, project)
	if detailed {
		fmt.Fprintf(stdout, "Manifest imports: %v\nLocked imports: %v\n", project.ManifestImports, project.LockedImports)
	}
	settings := mergeDescriptionSettings(insitu.Settings{}, project.Defaults)
	for _, name := range names {
		if waves {
			wave, ok := project.Waves[name]
			if !ok {
				return reportError(stderr, fmt.Errorf("unknown wave %q", name))
			}
			describeWave(stdout, project, wave, settings, "", detailed)
		} else {
			if _, err := project.ResolveTask(name); err != nil && len(project.Incomplete) == 0 {
				return reportError(stderr, err)
			}
			describeTask(stdout, project, name, settings, insitu.Settings{}, "", detailed)
		}
	}
	return 0
}

func describeWave(out io.Writer, project *insitu.Project, wave insitu.Wave, inherited insitu.Settings, indent string, detailed bool) {
	settings := mergeDescriptionSettings(inherited, wave.Settings)
	fmt.Fprintf(out, "%swave %s\t%s\n", indent, wave.ID, wave.Name)
	if detailed {
		fmt.Fprintf(out, "%s  source: insitu.yml\n%s  parallel=%t timeout=%s die-on-error=%t\n", indent, indent, boolSetting(settings.Parallel, true), descriptionTimeout(settings.Timeout), boolSetting(settings.DieOnError, true))
	}
	for _, entry := range wave.Entries {
		fmt.Fprintf(out, "%s  entry %s", indent, entry.ID)
		if len(entry.Needs) != 0 {
			fmt.Fprintf(out, " needs=%s", strings.Join(entry.Needs, ","))
		}
		fmt.Fprintln(out)
		entrySettings := insitu.Settings{Parallel: entry.Parallel, Timeout: entry.Timeout, DieOnError: entry.DieOnError}
		if child, ok := project.Waves[entry.ID]; ok {
			// Entry settings take precedence over the nested wave.
			child.Settings = mergeDescriptionSettings(child.Settings, entrySettings)
			describeWave(out, project, child, settings, indent+"    ", detailed)
		} else {
			describeTask(out, project, entry.ID, settings, entrySettings, indent+"    ", detailed)
		}
	}
}

func describeTask(out io.Writer, project *insitu.Project, id string, inherited, entry insitu.Settings, indent string, detailed bool) {
	task, err := project.ResolveTask(id)
	if err != nil {
		fmt.Fprintf(out, "%stask %s (unavailable: %s)\n", indent, id, err)
		return
	}
	fmt.Fprintf(out, "%stask %s\t%s\n", indent, task.ID, task.Name)
	if detailed {
		settings := mergeDescriptionSettings(inherited, insitu.Settings{Timeout: task.Timeout, DieOnError: task.DieOnError})
		settings = mergeDescriptionSettings(settings, entry)
		fmt.Fprintf(out, "%s  command: %s\n%s  directory: %s\n%s  source: %s\n%s  timeout=%s die-on-error=%t verbose=%t\n",
			indent, task.Command, indent, project.TaskDirectory(task), indent, task.Source, indent,
			descriptionTimeout(settings.Timeout), boolSetting(settings.DieOnError, true), task.Verbose)
	}
}

func mergeDescriptionSettings(base, override insitu.Settings) insitu.Settings {
	if override.Parallel != nil {
		base.Parallel = override.Parallel
	}
	if override.Timeout != 0 {
		base.Timeout = override.Timeout
	}
	if override.DieOnError != nil {
		base.DieOnError = override.DieOnError
	}
	return base
}

func boolSetting(value *bool, fallback bool) bool {
	if value == nil {
		return fallback
	}
	return *value
}

func descriptionTimeout(value insitu.Duration) time.Duration {
	if value == 0 {
		return 5 * time.Minute
	}
	return time.Duration(value)
}
