#!/usr/bin/env bash

set -eu

# Die if RELEASE_TAG is not set
: "${RELEASE_TAG:?Set RELEASE_TAG to the release tag}"

## Allow overriding verification checks via environment variables
VERIFY_TAG_REGEXP=${VERIFY_TAG_REGEXP-true}
VERIFY_TAG_ON_MAIN=${VERIFY_TAG_ON_MAIN-true}
VERIFY_CHECKOUT_CLEAN=${VERIFY_CHECKOUT_CLEAN-true}
VERIFY_TAG_SIGNED=${VERIFY_TAG_SIGNED-true}
VERIFY_COMMIT_SIGNED=${VERIFY_COMMIT_SIGNED-true}

## Die if RELEASE_TAG does not exist - can not be overridden
if ! commit=$(git rev-parse --verify "refs/tags/${RELEASE_TAG}^{commit}" 2>/dev/null); then
  echo "Release tag does not exist: $RELEASE_TAG" >&2
  exit 1
fi

## Die if RELEASE_TAG is not checked out - can not be overridden
if [ "$(git rev-parse HEAD)" != "$commit" ]; then
  echo "Check out release tag $RELEASE_TAG before publishing" >&2
  exit 1
fi

verify_signature() {
  if ! verified=$(gh api "repos/{owner}/{repo}/git/$1/$2" --jq '.verification.verified'); then
    echo "Failed to get GitHub signature verification for $1 $2" >&2
    exit 1
  fi
  if [ "$verified" != true ]; then
    echo "GitHub has not verified the signature for $1 $2" >&2
    exit 1
  fi
}

if [ "$VERIFY_TAG_SIGNED" = true ]; then
  tag=$(git rev-parse --verify "refs/tags/$RELEASE_TAG")
  if [ "$(git cat-file -t "$tag")" != tag ]; then
    echo "Release tag $RELEASE_TAG must be an annotated tag" >&2
    exit 1
  fi
  verify_signature tags "$tag"
fi

if [ "$VERIFY_COMMIT_SIGNED" = true ]; then
  verify_signature commits "$commit"
fi

# SemVer RegExp as defined by https://semver.org/
semver='^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-((0|[1-9][0-9]*|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)(\.(0|[1-9][0-9]*|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*))*))?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$'

## Die if RELEASE_TAG is not a valid semantic version - can be overridden
if [ "$VERIFY_TAG_REGEXP" = true ] && ! printf '%s\n' "$RELEASE_TAG" | grep -Eq "$semver"; then
  echo "Invalid semantic version tag: $RELEASE_TAG" >&2
  exit 1
fi

## Die if RELEASE_TAG is not on origin/main - can be overridden
if [ "$VERIFY_TAG_ON_MAIN" = true ] && ! git merge-base --is-ancestor "$commit" refs/remotes/origin/main; then
  echo "Release tag $RELEASE_TAG is not on origin/main" >&2
  exit 1
fi

## Die if checkout is dirty - can be overridden
if [ "$VERIFY_CHECKOUT_CLEAN" = true ]; then
  status=$(git status --porcelain)
  if [ -n "$status" ]; then
    echo "Release checkout must be clean" >&2
    exit 1
  fi
fi