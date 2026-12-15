#!/usr/bin/env bash
set -euo pipefail

pacman -Syu --noconfirm --needed pacman-contrib git

# The workspace is mounted from the runner. makepkg requires a non-root user.
owner=$(stat -c '%u' packages)
group=$(stat -c '%g' packages)
HOME=$(mktemp -d)
export HOME
chown "$owner:$group" "$HOME"

exec setpriv --reuid "$owner" --regid "$group" --clear-groups ./.aur-updater update --pr-body .aur-pr-body.md
