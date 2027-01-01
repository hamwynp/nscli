#!/usr/bin/env bash
# Build nscli and nstui and install them for the current user, in ~/.local/bin (or $PREFIX/bin).
# Use --no-build to just reinstall.
set -euo pipefail
cd "$(dirname "$0")/.."

[[ "${1:-}" == "--no-build" ]] || scripts/build.sh
[[ -x build/nscli && -x build/nstui ]] || { echo "nothing in build/ - run scripts/build.sh first" >&2; exit 1; }

prefix="${PREFIX:-$HOME/.local}"
install -Dm755 build/nscli "$prefix/bin/nscli"
install -Dm755 build/nstui "$prefix/bin/nstui"
echo "Installed: $prefix/bin/nscli and nstui"

# a daemon of this computer should run the new build too
if systemctl --user is-active --quiet nscli 2>/dev/null; then
  "$prefix/bin/nscli" service restart
fi
