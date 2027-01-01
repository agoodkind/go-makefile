#!/usr/bin/env bash
set -euo pipefail

go_bin="$(go env GOPATH)/bin"
echo "${go_bin}" >> "${GITHUB_PATH}"

if [[ ! -x "${go_bin}/quill" ]]; then
  go install "github.com/anchore/quill/cmd/quill@${QUILL_VERSION}"
fi
