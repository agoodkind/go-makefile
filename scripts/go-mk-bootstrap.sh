#!/usr/bin/env bash
# go-mk-bootstrap.sh: obtain the go-mk engine, then exec provision.
#
# bootstrap.mk delegates here so fetch policy lives in a fetched file rather
# than in the copy each consumer commits. This script only obtains go-mk.
# Provisioning (codeload ETag/304, stage-then-rename, reuse) is go-mk provision.

set -euo pipefail

GO_MK_API_REPO="${GO_MK_API_REPO:-agoodkind/go-makefile}"
GO_MK_API_REF="${GO_MK_API_REF:-main}"
GO_MK_CODELOAD_BASE="${GO_MK_CODELOAD_BASE:-https://codeload.github.com}"
GO_MK_RELEASE_BASE_URL="${GO_MK_RELEASE_BASE_URL:-https://github.com}"
GO_MK_DEV_DIR="${GO_MK_DEV_DIR:-}"
GO_MK_MODULES="${GO_MK_MODULES:-}"
MAKE_DIR=".make"
GO_MK_OUTPUT="${MAKE_DIR}/go-mk"

# engine_provides reports whether a go-mk binary advertises one command.
#
# The output is captured before it is matched rather than piped into grep. Under
# `set -o pipefail`, `binary -flags | grep -q name` fails the whole pipeline when
# grep exits on its first match and the binary then dies of SIGPIPE, so a binary
# that DOES provide the command reads as one that does not. That reinstalls the
# engine from upstream, and the run then execs a binary older than the command
# it is about to call. Measured before this change: the helper subset failed
# three runs in five with unknown command "provision", against a consumer whose
# engine had just been seeded with a build that has it.
engine_provides() {
    local binary_path="$1"
    local command_name="$2"
    local advertised

    advertised=$("${binary_path}" -flags 2>/dev/null) || return 1
    case "${advertised}" in
        *"Name: ${command_name}"*) return 0 ;;
        *) return 1 ;;
    esac
}

obtain_go_mk() {
    mkdir -p "${MAKE_DIR}"
    # go build -C treats a relative -o as relative to the changed directory, so
    # the consumer tree path must be absolute.
    local output_path
    output_path="$(pwd)/${GO_MK_OUTPUT}"
    if [[ -n "${GO_MK_DEV_DIR}" ]] && command -v go >/dev/null 2>&1 \
        && [[ -d "${GO_MK_DEV_DIR}/cmd/go-mk" ]]; then
        local tmp_path
        tmp_path=$(mktemp "${output_path}.XXXXXX") || return 1
        if go build -C "${GO_MK_DEV_DIR}" -o "${tmp_path}" ./cmd/go-mk \
            && mv "${tmp_path}" "${output_path}"; then
            printf '%s\n' "${output_path}"
            return 0
        fi
        rm -f "${tmp_path}"
    fi
    # An existing binary is reused only when it provides the command this script
    # is about to exec. Testing that it merely exists would reuse an engine from
    # before provision was added and then fail on the exec, which is exactly what
    # a consumer meets on the run after this script first replaces its
    # predecessor.
    # A symlink here is an engine some earlier version shared with every other
    # consumer on the machine. It is replaced rather than reused, whatever it
    # currently points at, so this consumer ends up owning its own binary.
    if [[ ! -L "${output_path}" && -f "${output_path}" && -x "${output_path}" ]] \
        && engine_provides "${output_path}" "provision"; then
        printf '%s\n' "${output_path}"
        return 0
    fi
    download_go_mk_release "${output_path}"
}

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

# download_go_mk_release fetches a prebuilt go-mk archive from GitHub Releases
# into a staging directory beside the consumer's .make/go-mk, verifies its
# SHA-256 digest against the release's checksums.txt, validates `provision`, and
# atomically renames it into place.
download_go_mk_release() {
    local output_path="$1"
    local os_name
    local arch_name
    local release_base
    local latest_url
    local redirect_url
    local tag
    local staging
    local asset_name
    local download_base

    os_name=$(detect_release_os) || return 1
    arch_name=$(detect_release_arch) || return 1
    if ! command -v curl >/dev/null 2>&1; then
        printf '%s\n' "error: could not obtain go-mk; curl is not on PATH" >&2
        return 1
    fi
    if ! command -v tar >/dev/null 2>&1; then
        printf '%s\n' "error: could not obtain go-mk; tar is not on PATH" >&2
        return 1
    fi

    release_base="${GO_MK_RELEASE_BASE_URL%/}"
    latest_url="${release_base}/${GO_MK_API_REPO}/releases/latest"
    if ! redirect_url=$(curl -fsSI --connect-timeout 5 --max-time 15 -o /dev/null -w '%{redirect_url}' "${latest_url}"); then
        printf '%s\n' "error: could not query latest go-mk release at ${latest_url}" >&2
        return 1
    fi
    redirect_url="${redirect_url%$'\r'}"
    case "${redirect_url}" in
        */releases/tag/*) ;;
        *)
            printf '%s\n' "error: unexpected latest release redirect URL: ${redirect_url}" >&2
            return 1
            ;;
    esac
    tag="${redirect_url##*/releases/tag/}"
    tag="${tag%%\?*}"
    tag="${tag%%#*}"
    tag="${tag%/}"
    if [[ -z "${tag}" ]]; then
        printf '%s\n' "error: could not extract release tag from redirect URL: ${redirect_url}" >&2
        return 1
    fi

    staging=$(mktemp -d "$(dirname "${output_path}")/.go-mk-release.XXXXXX") || return 1
    asset_name="go-mk_${os_name}_${arch_name}.tar.gz"
    download_base="${release_base}/${GO_MK_API_REPO}/releases/download/${tag}"

    if ! curl -fsSL --connect-timeout 5 --max-time 30 --retry 3 --retry-delay 2 --retry-max-time 10 \
        -o "${staging}/checksums.txt" "${download_base}/checksums.txt"; then
        rm -rf "${staging}"
        printf '%s\n' "error: could not download ${download_base}/checksums.txt" >&2
        return 1
    fi
    if ! curl -fsSL --connect-timeout 5 --max-time 30 --retry 3 --retry-delay 2 --retry-max-time 10 \
        -o "${staging}/${asset_name}" "${download_base}/${asset_name}"; then
        rm -rf "${staging}"
        printf '%s\n' "error: could not download ${download_base}/${asset_name}" >&2
        return 1
    fi
    if ! verify_release_checksum "${staging}/checksums.txt" "${staging}/${asset_name}" "${asset_name}"; then
        rm -rf "${staging}"
        return 1
    fi
    if ! tar -xzf "${staging}/${asset_name}" -C "${staging}"; then
        rm -rf "${staging}"
        printf '%s\n' "error: could not extract ${asset_name}" >&2
        return 1
    fi
    if [[ -L "${staging}/go-mk" || ! -f "${staging}/go-mk" ]]; then
        rm -rf "${staging}"
        printf '%s\n' "error: release archive ${asset_name} did not contain regular file go-mk" >&2
        return 1
    fi
    if ! chmod +x "${staging}/go-mk"; then
        rm -rf "${staging}"
        printf '%s\n' "error: could not mark ${staging}/go-mk executable" >&2
        return 1
    fi
    if ! engine_provides "${staging}/go-mk" "provision"; then
        rm -rf "${staging}"
        printf '%s\n' "error: downloaded go-mk release ${tag} does not provide provision" >&2
        return 1
    fi
    if ! mv "${staging}/go-mk" "${output_path}"; then
        rm -rf "${staging}"
        printf '%s\n' "error: could not install go-mk into ${output_path}" >&2
        return 1
    fi
    rm -rf "${staging}"
    printf '%s\n' "${output_path}"
}

go_mk_bin=$(obtain_go_mk) || exit 1
exec env \
    GO_MK_API_REPO="${GO_MK_API_REPO}" \
    GO_MK_API_REF="${GO_MK_API_REF}" \
    GO_MK_MODULES="${GO_MK_MODULES}" \
    GO_MK_CODELOAD_BASE="${GO_MK_CODELOAD_BASE}" \
    GO_MK_RELEASE_BASE_URL="${GO_MK_RELEASE_BASE_URL}" \
    GO_MK_DEV_DIR="${GO_MK_DEV_DIR}" \
    _GO_MK_PROVISIONED="${_GO_MK_PROVISIONED:-}" \
    "${go_mk_bin}" provision
