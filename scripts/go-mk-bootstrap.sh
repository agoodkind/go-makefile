#!/usr/bin/env bash
# Existing projects run this helper from their local copy of bootstrap.mk.
set -euo pipefail

GO_MK_API_REPO="${GO_MK_API_REPO:-agoodkind/go-makefile}"
GO_MK_API_REF="${GO_MK_API_REF:-main}"
GO_MK_CODELOAD_BASE="${GO_MK_CODELOAD_BASE:-https://codeload.github.com}"
GO_MK_RELEASE_BASE_URL="${GO_MK_RELEASE_BASE_URL:-https://github.com}"
GO_MK_DEV_DIR="${GO_MK_DEV_DIR:-}"
GO_MK_MODULES="${GO_MK_MODULES:-}"
MAKE_DIR=".make"
GO_MK_OUTPUT="${PWD}/${MAKE_DIR}/go-mk"
RELEASES="${GO_MK_RELEASE_BASE_URL%/}/${GO_MK_API_REPO}/releases"

# Older copies of bootstrap.mk pass GO_MK_SKIP_FETCH.
if [[ "${GO_MK_SKIP_FETCH:-}" == 1 ]]; then
    _GO_MK_PROVISIONED=1
fi

# Read the entire capability list before matching. An early pipe close can
# interrupt go-mk before it finishes writing the list.
provision_command() {
    local binary_path="$1"
    local advertised

    [[ -f "${binary_path}" && -x "${binary_path}" ]] || return 1
    advertised=$("${binary_path}" -flags) || return 1
    advertised=$'\n'"${advertised}"$'\n'
    [[ "${advertised}" == *$'\nName: provision\n'* ]] || return 1
    if [[ "${advertised}" == *$'\nName: provision-bundle\n'* ]]; then
        printf '%s\n' provision-bundle
    else
        printf '%s\n' provision
    fi
}

build_dev_engine() (
    local staging host_os host_arch
    staging=$(mktemp "${GO_MK_OUTPUT}.XXXXXX") || exit 1
    trap 'rm -f "${staging}"' EXIT
    host_os=$(go env GOHOSTOS) || exit 1
    host_arch=$(go env GOHOSTARCH) || exit 1
    CGO_ENABLED=0 GOOS="${host_os}" GOARCH="${host_arch}" go build -C "${GO_MK_DEV_DIR}" -o "${staging}" ./cmd/go-mk || exit 1
    provision_command "${staging}" || exit 1
    mv "${staging}" "${GO_MK_OUTPUT}"
)

detect_release_os() {
    local kernel_name
    kernel_name=$(uname -s)
    case "${kernel_name}" in
        Darwin) printf 'darwin\n' ;;
        Linux) printf 'linux\n' ;;
        *)
            printf '%s\n' "error: unsupported operating system for go-mk release: ${kernel_name}" >&2
            return 1
            ;;
    esac
}

detect_release_arch() {
    local machine_name
    machine_name=$(uname -m)
    case "${machine_name}" in
        arm64 | aarch64) printf 'arm64\n' ;;
        x86_64 | amd64) printf 'amd64\n' ;;
        *)
            printf '%s\n' "error: unsupported architecture for go-mk release: ${machine_name}" >&2
            return 1
            ;;
    esac
}

compute_sha256() {
    local file_path="$1"
    local line=""
    local digest=""

    if command -v sha256sum >/dev/null 2>&1; then
        line=$(sha256sum "${file_path}") || return 1
        read -r digest _ <<< "${line}"
        printf '%s\n' "${digest}"
        return 0
    fi
    if command -v shasum >/dev/null 2>&1; then
        line=$(shasum -a 256 "${file_path}") || return 1
        read -r digest _ <<< "${line}"
        printf '%s\n' "${digest}"
        return 0
    fi
    return 1
}

checksum_for_asset() {
    local checksums_path="$1"
    local asset_name="$2"
    local digest=""
    local name=""

    while read -r digest name _ || [[ -n "${digest}" ]]; do
        name="${name%$'\r'}"
        if [[ "${name}" == "${asset_name}" && -n "${digest}" ]]; then
            printf '%s\n' "${digest}"
            return 0
        fi
    done < "${checksums_path}"
    return 1
}

verify_release_checksum() {
    local checksums_path="$1"
    local asset_path="$2"
    local asset_name="$3"
    local expected_digest
    local actual_digest

    if ! expected_digest=$(checksum_for_asset "${checksums_path}" "${asset_name}"); then
        printf '%s\n' "error: checksums.txt did not include ${asset_name}" >&2
        return 1
    fi
    if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1; then
        printf '%s\n' "error: sha256sum or shasum is required to verify ${asset_name}" >&2
        return 1
    fi
    if ! actual_digest=$(compute_sha256 "${asset_path}"); then
        printf '%s\n' "error: failed to compute sha256 checksum for ${asset_name}" >&2
        return 1
    fi
    if [[ "${expected_digest}" != "${actual_digest}" ]]; then
        printf '%s\n' "error: checksum mismatch for ${asset_name}" >&2
        return 1
    fi
}

latest_release() {
    local url="${RELEASES}/latest"
    local redirect_url tag
    if ! redirect_url=$(curl -fsSI --connect-timeout 5 --max-time 15 --retry 3 --retry-delay 2 --retry-max-time 30 -o /dev/null -w '%{redirect_url}' "${url}"); then
        printf 'error: could not query latest go-mk release at %s\n' "${url}" >&2
        return 1
    fi
    redirect_url="${redirect_url%$'\r'}"
    case "${redirect_url}" in
        */releases/tag/*) ;;
        *)
            printf 'error: unexpected latest release redirect URL: %s\n' "${redirect_url}" >&2
            return 1
            ;;
    esac
    tag="${redirect_url##*/releases/tag/}"
    tag="${tag%%\?*}"
    tag="${tag%%#*}"
    tag="${tag%/}"
    if [[ -z "${tag}" ]]; then
        printf 'error: missing release tag in %s\n' "${redirect_url}" >&2
        return 1
    fi
    printf '%s\n' "${tag}"
}

is_current_release() {
    local binary_path="$1"
    local tag="$2"
    local info

    info=$("${binary_path}" version) || return 1
    [[ "${info%%$'\n'*}" == "version: ${tag}" ]]
}

download_go_mk_release() (
    local tag="$1"
    local download_base="${RELEASES}/download/${tag}"
    local destination="${2:-${GO_MK_OUTPUT}}"
    local os_name arch_name asset_name staging file candidate

    os_name=$(detect_release_os) || exit 1
    arch_name=$(detect_release_arch) || exit 1
    asset_name="go-mk_${os_name}_${arch_name}.tar.gz"
    staging=$(mktemp -d "${MAKE_DIR}/.go-mk-release.XXXXXX") || exit 1
    trap 'rm -rf "${staging}"' EXIT

    for file in checksums.txt "${asset_name}"; do
        curl -fsSL --connect-timeout 5 --max-time 30 --retry 3 --retry-delay 2 --retry-max-time 45 \
            -o "${staging}/${file}" "${download_base}/${file}" || exit 1
    done
    verify_release_checksum "${staging}/checksums.txt" "${staging}/${asset_name}" "${asset_name}" || exit 1
    tar -xzf "${staging}/${asset_name}" -C "${staging}" || exit 1
    candidate="${staging}/go-mk"
    if [[ -L "${candidate}" || ! -f "${candidate}" ]]; then
        printf 'error: %s did not contain a regular go-mk executable\n' "${asset_name}" >&2
        exit 1
    fi
    chmod +x "${candidate}" || exit 1
    local capability
    if ! capability=$(provision_command "${candidate}"); then
        printf 'error: go-mk release %s cannot provision assets\n' "${tag}" >&2
        exit 1
    fi
    if [[ "${capability}" == provision-bundle ]] && ! is_current_release "${candidate}" "${tag}"; then
        printf 'error: go-mk did not report the expected version %s\n' "${tag}" >&2
        exit 1
    fi
    mv "${candidate}" "${destination}" || exit 1
    printf '%s\n' "${capability}"
)

# Only full development checkouts can rebuild the binary from local sources.
has_local_engine() {
    [[ -n "${GO_MK_DEV_DIR}" && -d "${GO_MK_DEV_DIR}/cmd/go-mk" ]]
}

# Older caches contain the source archive and its shell helpers.
use_source_archive() {
    if [[ "${_GO_MK_PROVISIONED:-}" == 1 && -s .make/go.mk && -z "${_GO_MK_DIRECT:-}" ]] &&
        ! grep -q '^# go-mk release wrapper$' .make/go.mk; then
        return 0
    fi
    if has_local_engine; then
        return 1
    fi
    [[ -n "${GO_MK_DEV_DIR}" || "${GO_MK_API_REF}" != main || "${GO_MK_CODELOAD_BASE}" != https://codeload.github.com ]]
}

select_engine() {
    local cached_command="" tag

    if [[ -n "${GO_MK_BIN:-}" ]]; then
        GO_MK_OUTPUT="${GO_MK_BIN}"
        if ! PROVISION_COMMAND=$(provision_command "${GO_MK_OUTPUT}"); then
            printf 'error: GO_MK_BIN must point to an executable that supports provision: %s\n' "${GO_MK_OUTPUT}" >&2
            return 1
        fi
        return
    fi
    if [[ "${_GO_MK_PROVISIONED:-}" == 1 ]]; then
        if [[ -L "${GO_MK_OUTPUT}" ]] || ! PROVISION_COMMAND=$(provision_command "${GO_MK_OUTPUT}"); then
            printf 'error: offline builds require a working %s\n' "${GO_MK_OUTPUT}" >&2
            return 1
        fi
        return
    fi
    if has_local_engine; then
        PROVISION_COMMAND=$(build_dev_engine)
        return
    fi
    if [[ ! -L "${GO_MK_OUTPUT}" ]] && cached_command=$(provision_command "${GO_MK_OUTPUT}"); then
        if use_source_archive; then
            PROVISION_COMMAND=provision
            return
        fi
    fi

    if tag=$(latest_release); then
        if [[ -n "${cached_command}" ]] && is_current_release "${GO_MK_OUTPUT}" "${tag}"; then
            PROVISION_COMMAND="${cached_command}"
            return
        fi
        if PROVISION_COMMAND=$(download_go_mk_release "${tag}"); then
            return
        fi
    fi
    if [[ -z "${cached_command}" ]]; then
        printf 'error: go-mk update failed and %s is unavailable\n' "${GO_MK_OUTPUT}" >&2
        return 1
    fi
    printf 'warning: go-mk update failed. Reusing %s.\n' "${GO_MK_OUTPUT}" >&2
    PROVISION_COMMAND="${cached_command}"
}

# A smoke test must download a fresh binary without replacing the working one.
smoke_fetch() (
    local staging tag
    if [[ "${_GO_MK_PROVISIONED:-}" == 1 ]]; then
        printf 'smoke-fetch requires network access. Disable offline mode.\n' >&2
        exit 1
    fi
    staging=$(mktemp -d "${MAKE_DIR}/.go-mk-smoke.XXXXXX")
    trap 'rm -rf "${staging}"' EXIT
    tag=$(latest_release)
    download_go_mk_release "${tag}" "${staging}/go-mk" >/dev/null
)

mkdir -p "${MAKE_DIR}"
if [[ "${1:-}" == smoke-fetch ]]; then
    smoke_fetch
    exit 0
fi
select_engine
if use_source_archive; then
    PROVISION_COMMAND=provision
fi
if [[ "${_GO_MK_DIRECT:-}" == 1 && "${PROVISION_COMMAND}" == provision ]]; then
    printf '%s\n' legacy
    exit 0
fi
export GO_MK_API_REPO GO_MK_API_REF GO_MK_MODULES GO_MK_CODELOAD_BASE
export GO_MK_RELEASE_BASE_URL GO_MK_DEV_DIR _GO_MK_PROVISIONED
exec "${GO_MK_OUTPUT}" "${PROVISION_COMMAND}"
