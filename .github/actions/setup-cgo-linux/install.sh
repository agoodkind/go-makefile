#!/usr/bin/env bash
set -euo pipefail

if [[ -z "${APT_PACKAGES:-}" ]]; then
  exit 0
fi

read -r -a packages <<< "${APT_PACKAGES}"
sudo apt-get install --update -y "${packages[@]}"
