#!/bin/sh
# Prints the version to stamp into a local build: the release tag when HEAD is
# one, otherwise <branch>-<7-char commit> (for example main-21afb32), the same
# scheme CI uses for published images. Outside a git checkout it prints "dev".
set -eu

if tag="$(git describe --tags --exact-match 2>/dev/null)"; then
  printf '%s\n' "$tag"
  exit 0
fi
if commit="$(git rev-parse --short=7 HEAD 2>/dev/null)"; then
  branch="$(git rev-parse --abbrev-ref HEAD | tr -c 'A-Za-z0-9._\n-' '-')"
  printf '%s-%s\n' "$branch" "$commit"
  exit 0
fi
printf 'dev\n'
