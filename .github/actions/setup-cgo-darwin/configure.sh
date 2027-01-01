#!/usr/bin/env bash
set -euo pipefail

wrapper_dir="${RUNNER_TEMP}/ccache-masquerade"
mkdir -p "${wrapper_dir}"

ccache_bin="$(command -v ccache)"
ln -sf "${ccache_bin}" "${wrapper_dir}/${CROSS_CC}"
ln -sf "${ccache_bin}" "${wrapper_dir}/${CROSS_CXX}"
echo "${wrapper_dir}" >> "${GITHUB_PATH}"

{
  echo "GO_MK_TARGET_GOOS=darwin"
  echo "GO_MK_TARGET_GOARCH=${TARGET_GOARCH}"
  echo "GO_MK_CC=${CROSS_CC}"
  echo "GO_MK_CXX=${CROSS_CXX}"
} >> "${GITHUB_ENV}"
