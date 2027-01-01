#!/usr/bin/env bash
# Put nscli on a Linux server you reach with ssh, and run it there as a service of your user.
#   scripts/deploy.sh <ssh name>        run it again to update
set -euo pipefail
cd "$(dirname "$0")/.."

host="${1:?usage: scripts/deploy.sh <ssh name>}"
case "$(ssh "$host" uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  armv7* | armv6*) arch=arm ;;
  *) echo "don't know this server's processor" >&2; exit 1 ;;
esac

out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT
GOOS=linux GOARCH=$arch scripts/build.sh --out "$out"

ssh "$host" 'mkdir -p ~/.local/bin'
scp -qC "$out/nscli" "$host:.local/bin/nscli.new"
# moved into place, so a running daemon isn't written over
ssh "$host" 'chmod 755 ~/.local/bin/nscli.new && mv ~/.local/bin/nscli.new ~/.local/bin/nscli && ~/.local/bin/nscli service install'
