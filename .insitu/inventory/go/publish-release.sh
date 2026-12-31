#!/usr/bin/env bash

set -eu

# Die if RELEASE_TAG is not set
: "${RELEASE_TAG:?Set RELEASE_TAG to the release tag}"

OSARCH=${OSARCH-"linux-amd64 linux-arm64 darwin-amd64 darwin-arm64"}
RELEASE_DIR=${RELEASE_DIR-"release"}

## Verify that all release binaries exist
for target in $OSARCH; do
  if [ ! -f "$RELEASE_DIR/gh-insitu-$target" ]; then
    echo "Missing release binary: $RELEASE_DIR/gh-insitu-$target" >&2
    exit 1
  fi
done

# write the version.txt file
commit=$(git rev-parse HEAD)
printf 'Build from %s\nTag: %s\nCommit: %s\n' \
  "github.com/mindovermachine-dev/gh-insitu" "$RELEASE_TAG" "$commit" > "$RELEASE_DIR/version.txt"

# generate the release note 
gh semver note --from `gh tt semver --prefix v` --to "$RELEASE_TAG" --filename "$RELEASE_DIR/release-note.txt"


# prepare the arguments for the gh release create command
set -- --verify-tag --notes-file "$RELEASE_DIR/release-note.txt" --title "$RELEASE_TAG"

# determine if the release is a prerelease or draft based on the tag
case "${RELEASE_TAG%%+*}" in
  *-*) set -- "$@" --prerelease ;;
  *) case "$RELEASE_TAG" in *+*) set -- "$@" --draft ;; esac ;;
esac


gh release create "$RELEASE_TAG" "$@" "$RELEASE_DIR/*"