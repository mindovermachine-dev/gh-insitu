---
title: GitHub InSitu
description: Run configured InSitu tasks and waves through GitHub CLI.
sidebar:
  order: 1
redirectFrom: /
---

GitHub InSitu is a GitHub CLI extension for running task commands declared in
`insitu.inventory.yml` and named waves in `insitu.yml`.

```sh
gh insitu wave checks deploy
gh insitu task build
gh insitu list --tasks --waves
gh insitu wave checks --describe --detailed
gh insitu fetch
gh insitu fetch --sync
```

`wave` runs named waves in argument order. Plain `list` shows waves; use
`--tasks` and `--waves` to select categories. `wave` and `task` accept
`--describe` to inspect without executing or posting statuses; add
`--detailed` for commands, effective settings, directories, sources, and
manifest/lock differences. Offline inspection reports incomplete inventories.

In a terminal, `wave` and `task` show live progress: finished tasks in the order
they complete, with their duration, followed by the tasks still to run. Output
of failed tasks is printed below the list, under the task name. Successful task
output is hidden unless the task has `verbose: true` or you pass `--verbose`.
Local non-interactive and GitHub Actions output is append-only and verbose: each
task's output follows its line. Use `--append-only` to disable live redraws.
stdout and stderr of a task are always combined. `task --timeout 30s` overrides
the task timeout; `wave --die-on-error=false` forces continuation even through
nested waves, but any failure still produces a nonzero exit.

In GitHub Actions, each task receives a pending, success, or failure commit
status using its ID as the context. The workflow token needs `statuses: write`.
Use `gh insitu wave checks --mark-pending` to set pending statuses for all
selected tasks without executing them. An unresolved selection posts nothing;
otherwise all statuses are attempted and any failure fails the command.

Only `fetch` downloads inventories. It resolves the manifest and writes a
lock, even when there are no remote imports. `fetch --sync` reads the lock
instead of the manifest and restores each locked folder exactly, including
removing extra files. It requires an existing lock, never modifies it, and fails
if the fetched content differs from the lock.

## Project files

Create `.insitu/insitu.yml` with defaults and waves, and
`.insitu/insitu.inventory.yml` with task definitions and optional imports:

```yaml
# .insitu/insitu.yml
defaults:
  timeout: 5m
  die-on-error: true

waves:
  - id: checks
    entries:
      - id: lint
      - id: test
```

```yaml
# .insitu/insitu.inventory.yml
inventory:
  - id: lint
    command: go vet ./...
  - id: test
    command: go test ./...
```

Run `gh insitu` commands from the project root. If any InSitu control file exists in
`.insitu/`, that directory is used for all of them; incomplete configuration
there is an error. When none exist, root-level control files remain supported.
The lock and cache are stored alongside the selected control files.

Tasks require nonempty `id` and `command`. Waves and tasks share an ID
namespace. A local `@` import resolves relative to `insitu.inventory.yml`. A
GitHub import has the form `@@owner/repo[@ref] inventory-name`; refs default
to `main` and may include `/`. The selected inventory folder is checked at the
repository root first, then under `insitu/`, then under `inventory/`. The first
existing folder must contain `insitu.inventory.yml` or `inventory.yml`; when both
exist, `insitu.inventory.yml` takes precedence.

For example, import the shared GPG setup in `.insitu/insitu.inventory.yml`:

```yaml
inventory:
  - "@@mindovermachine-dev/how-we-work gpg-auth"
```

After `gh insitu fetch`, run `gh insitu task gpg-auth`, or add `gpg-auth` to a wave
in `insitu.yml`. The helper configures Git signing when its GPG variables are set;
its cached script must remain available for subsequent Git signing.

Local-only projects do not need GitHub authentication, a lock file, or a cache.
The lock selects active remote imports even when the manifest differs.
Downloads are cached under `.insitu.cache/` in the control-file directory, as
`.insitu.cache/github.com/<owner>/<repo>/<inventory>/`. The lock records the
commit and a digest of every file, so one project can use only one revision of
an inventory. A cache that differs from the lock is not used until
`gh insitu fetch --sync` restores it.
Local tasks can run without a lock when their definitions are unambiguous;
unavailable remote definitions that could affect a selection prevent execution.
Local imports override remote imports, and direct project tasks override both;
within each category later imports replace the entire earlier task.

## Working directory and `?/`

Every task runs in the directory where you started `gh insitu`, whether it is
defined by the project or imported, just like an npm script. To reach files
that travel with an inventory, start the path with `?/`, which means "the folder
of the inventory that defines this task":

```yaml
inventory:
  - id: gpg-auth
    command: "?/gpg-container.sh"
```

InSitu replaces `?/` with that folder's absolute path before the shell runs, at
the start of the command or after whitespace, a quote, `=`, or a shell
operator. Quote it when the folder may contain spaces. It works in inventory
commands only; a script reaches its own neighbors with `$(dirname "$0")`.
`./`, `../`, and `~/` keep their usual meaning. `--describe --detailed` shows
the expanded command.

Remote inventories cache all regular files beneath the selected folder,
preserving executable permissions, so tasks can use them offline. Symlinks and
submodules in imported folders are unsupported.

Older lock formats are not supported. Run `gh insitu fetch` after upgrading to
create a new lock and folder cache. Shared inventories that called a script as
`./script` must now use `?/script`. An old `.insitu.cache/imports/` folder can
be deleted once nothing points into it; for `gpg-auth`, run the task again first
so that Git's `gpg.program` moves to the new cache path.

## Migrating from the legacy extension

Replace `gh insitu run` with `gh insitu wave`. Convert the legacy single
`.insitu.yml` into `insitu.yml` and `insitu.inventory.yml`; move wave `checks`
to `entries` with `id` fields. Rename task/wave ID collisions: both share one
namespace. Waves now default to parallel execution and stop on error; set
`parallel: false` or `die-on-error: false` where legacy behavior is needed.
Already-running parallel tasks finish when a wave stops.

Remove legacy `defaults.verbose`, which did not control legacy command output;
use task-level `verbose: true` when needed. The legacy `--config`, `--plan`,
`init`, `set-status`, and `boilerplate` commands or options are retired. Use
`list` and `--describe` instead of `--plan`. Select another project with a
subshell such as `(cd other-project && gh insitu wave checks)`. For standalone
GitHub statuses, use `gh api --method POST repos/OWNER/REPO/statuses/SHA` with
the desired `state`, `context`, and `description` fields.

## Trust and cache

Task commands are shell commands. Loading project files, fetching inventories,
and syncing do not execute commands; `gh insitu task` and `gh insitu wave` do. Only
run projects and imported inventories you trust. Imported folder files are
cached as regular files; symlinks and submodules are rejected.

## Development

Use the Go 1.24+ dev container, or run `bash scripts/bootstrap.sh` explicitly
in a cloud sandbox. The bootstrap requires `gh`; checks requiring GitHub access
also require working GitHub authentication and network access. The standard
regression command is `bash scripts/test.sh` and writes coverage output to
`/tmp/gh-insitu-coverage.out` (override with `COVERAGE_FILE`). Run
`gh insitu wave trunk-worthy` for the full gate locally and in CI. The
repository's `.insitu/` control files import shared and local inventories.
Bootstrap installs the latest `mindovermachine-dev/gh-insitu` when absent and
fetches the locked inventories; if the older extension is installed, remove it
before bootstrapping. CI installs the extension built from the checkout instead.
The Go checks use `GOWORK=off` and the published Core module. Documentation builds require
`npm ci && npm run build`.

For sibling-checkout development, create a shared workspace outside the
repositories, such as `/workspaces/mom/go.work`, containing both modules. Run
Go commands directly with `GOWORK=/workspaces/mom/go.work` to use the sibling
checkout. The full gate does not require a sibling checkout. Work through the
issue branch and `gh tt wrapup`; the human maintainer runs `gh tt deliver`.
