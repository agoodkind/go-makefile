#!/usr/bin/env bash
set -euo pipefail

# Install scripts/go-mk-bootstrap.sh into one or more module directories so
# bootstrap.mk skips downloading the helper from raw.githubusercontent.com.

if [[ -n "${GO_MK_DEV_DIR:-}" ]]; then
    exit 0
fi

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
SOURCE_HELPER="${SCRIPT_DIR}/../../../scripts/go-mk-bootstrap.sh"

if [[ ! -s "${SOURCE_HELPER}" ]]; then
    printf 'error: missing bootstrap helper at %s\n' "${SOURCE_HELPER}" >&2
    exit 1
fi

install_into_dir() {
    local target_dir="$1"
    local dest_dir="${target_dir}/.make/scripts"
    local dest_file="${dest_dir}/go-mk-bootstrap.sh"
    local tmp_file

    if [[ -s "${dest_file}" ]]; then
        return 0
    fi

    mkdir -p "${dest_dir}"
    tmp_file=$(mktemp "${dest_file}.tmp.XXXXXX")
    if cp "${SOURCE_HELPER}" "${tmp_file}" && chmod +x "${tmp_file}" && mv "${tmp_file}" "${dest_file}"; then
        return 0
    fi
    rm -f "${tmp_file}"
    printf 'error: could not install %s\n' "${dest_file}" >&2
    return 1
}

if [[ "$#" -gt 0 ]]; then
    for dir in "$@"; do
        if [[ -n "${dir}" ]]; then
            install_into_dir "${dir}"
        fi
    done
    exit 0
fi

if [[ -n "${GO_MK_BOOTSTRAP_DIRS:-}" ]]; then
    while IFS= read -r line || [[ -n "${line}" ]]; do
        if [[ ! "${line}" =~ [^[:space:]] ]]; then
            continue
        fi
        read -r -a dirs <<< "${line}"
        for dir in "${dirs[@]}"; do
            if [[ -n "${dir}" ]]; then
                install_into_dir "${dir}"
            fi
        done
    done <<< "${GO_MK_BOOTSTRAP_DIRS}"
    exit 0
fi

install_into_dir "${GO_MK_BOOTSTRAP_DIR:-.}"
