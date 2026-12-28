#!/bin/sh
# Compatibility entry point for the optional simulator integration.
set -eu
exec "$(dirname "$0")/../scripts/build.sh" "$@"
