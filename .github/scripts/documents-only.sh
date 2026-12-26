#!/usr/bin/env bash
# Prints documents_only=yes when the commit under test is a pull request that only touches
# documents, and nothing otherwise. A pull request is checked out merged into its base,
# which is the commit's first parent. Renames count as a removal and an addition: code
# moved under docs/ is code that went away.
set -euo pipefail

[[ $GITHUB_EVENT_NAME == pull_request ]] || exit 0

changed=$(git diff --name-only --no-renames HEAD^1 HEAD)
if ! grep -qvE '^docs/|\.md$' <<< "$changed"; then
  echo "documents_only=yes"
fi
