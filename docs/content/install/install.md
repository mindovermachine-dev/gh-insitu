---
title: Installation
description: Build and install the GitHub InSitu CLI extension.
sidebar:
  order: 1
---

## Build from a checkout

Requirements: Go 1.24 or newer and GitHub CLI. From the repository root, build
and run the current checkout directly:

```sh
mkdir -p release
GOWORK=off go build -o release/gh-insitu ./cmd/gh-insitu
./release/gh-insitu --help
```

Install the latest stable extension with:

```sh
gh extension install mindovermachine-dev/gh-insitu
```

If the [older InSitu extension](https://github.com/devx-cafe/gh-insitu) is
installed, remove it first with
`gh ext remove insitu`; both extensions use the same command name. A specific
release, including a prerelease, can be installed with `--pin <tag>`.

Precompiled releases support Linux and macOS on amd64 and arm64. Windows users
should use WSL. Task execution requires a POSIX-compatible `sh` on `PATH`.

## Building release binaries

Run `gh insitu wave release-build` from a prepared checkout to build all four
binaries in `release/`. The same InSitu task is used by the release workflow.
Go 1.24 or newer is required.

After delivery to `main`, pushing a semantic version tag on a `main` commit
triggers the release workflow. It verifies the tag, builds the binaries, and
creates a GitHub Release. By default, the tag must be annotated and GitHub
must report both its signature and the commit's signature as verified. Tags with a
prerelease suffix create prereleases; tags with build metadata and no
prerelease suffix create drafts. To run the workflow manually, select the
release tag as the workflow ref. Publishing requires repository contents and
commit-status permissions.
