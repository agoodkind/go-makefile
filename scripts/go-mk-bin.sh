#!/usr/bin/env bash
set -euo pipefail

# Thin wrapper for an old go.mk that still calls this script. Obtain a go-mk
# that understands resolve-bin, then exec it. Do not exec inside a subshell:
# that leaves this process running an older engine afterward.

OUTPUT="${_GO_MK_ROOT:-${GO_MK_ROOT:-$(pwd)}}/.make/go-mk"
if [[ "${OUTPUT}" != /* ]]; then
    OUTPUT="$(pwd)/${OUTPUT}"
fi

# engine_provides reports whether a go-mk binary advertises one command. The
# output is captured before it is matched: piping into `grep -q` under pipefail
# fails the pipeline when grep exits early and the binary dies of SIGPIPE, so a
# binary that does provide the command reads as one that does not.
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

run_host_go() {
    local host_goos
    local host_goarch
    host_goos=$(go env GOHOSTOS) || return 1
    host_goarch=$(go env GOHOSTARCH) || return 1
    env CGO_ENABLED=0 GOOS="${host_goos}" GOARCH="${host_goarch}" "$@"
}

GO_MK_API_REPO="${GO_MK_API_REPO:-agoodkind/go-makefile}"
GO_MK_RELEASE_BASE_URL="${GO_MK_RELEASE_BASE_URL:-https://github.com}"

detect_release_os() {
    local kernel_name
    kernel_name=$(uname -s)
    case "${kernel_name}" in
        Darwin) printf 'darwin\n' ;;
        Linux) printf 'linux\n' ;;
        *)
            printf 'go-mk-bin: unsupported operating system for go-mk release: %s\n' "${kernel_name}" >&2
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
            printf 'go-mk-bin: unsupported architecture for go-mk release: %s\n' "${machine_name}" >&2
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
        printf 'go-mk-bin: checksums.txt did not include %s\n' "${asset_name}" >&2
        return 1
    fi
    if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1; then
        printf 'go-mk-bin: sha256sum or shasum is required to verify %s\n' "${asset_name}" >&2
        return 1
    fi
    if ! actual_digest=$(compute_sha256 "${asset_path}"); then
        printf 'go-mk-bin: failed to compute sha256 checksum for %s\n' "${asset_name}" >&2
        return 1
    fi
    if [[ "${expected_digest}" != "${actual_digest}" ]]; then
        printf 'go-mk-bin: checksum mismatch for %s\n' "${asset_name}" >&2
        return 1
    fi
}

download_go_mk_release() {
    local output_path="$1"
    local required_command="$2"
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
        printf 'go-mk-bin: curl is not on PATH\n' >&2
        return 1
    fi
    if ! command -v tar >/dev/null 2>&1; then
        printf 'go-mk-bin: tar is not on PATH\n' >&2
        return 1
    fi

    release_base="${GO_MK_RELEASE_BASE_URL%/}"
    latest_url="${release_base}/${GO_MK_API_REPO}/releases/latest"
    if ! redirect_url=$(curl -fsSI --connect-timeout 5 --max-time 15 --retry 3 --retry-delay 2 --retry-max-time 30 -o /dev/null -w '%{redirect_url}' "${latest_url}"); then
        printf 'go-mk-bin: could not query latest go-mk release at %s\n' "${latest_url}" >&2
        return 1
    fi
    redirect_url="${redirect_url%$'\r'}"
    case "${redirect_url}" in
        */releases/tag/*) ;;
        *)
            printf 'go-mk-bin: unexpected latest release redirect URL: %s\n' "${redirect_url}" >&2
            return 1
            ;;
    esac
    tag="${redirect_url##*/releases/tag/}"
    tag="${tag%%\?*}"
    tag="${tag%%#*}"
    tag="${tag%/}"
    if [[ -z "${tag}" ]]; then
        printf 'go-mk-bin: could not extract release tag from redirect URL: %s\n' "${redirect_url}" >&2
        return 1
    fi

    staging=$(mktemp -d "$(dirname "${output_path}")/.go-mk-release.XXXXXX") || return 1
    asset_name="go-mk_${os_name}_${arch_name}.tar.gz"
    download_base="${release_base}/${GO_MK_API_REPO}/releases/download/${tag}"

    if ! curl -fsSL --connect-timeout 5 --max-time 30 --retry 3 --retry-delay 2 --retry-max-time 45 \
        -o "${staging}/checksums.txt" "${download_base}/checksums.txt"; then
        rm -rf "${staging}"
        printf 'go-mk-bin: could not download %s/checksums.txt\n' "${download_base}" >&2
        return 1
    fi
    if ! curl -fsSL --connect-timeout 5 --max-time 30 --retry 3 --retry-delay 2 --retry-max-time 45 \
        -o "${staging}/${asset_name}" "${download_base}/${asset_name}"; then
        rm -rf "${staging}"
        printf 'go-mk-bin: could not download %s/%s\n' "${download_base}" "${asset_name}" >&2
        return 1
    fi
    if ! verify_release_checksum "${staging}/checksums.txt" "${staging}/${asset_name}" "${asset_name}"; then
        rm -rf "${staging}"
        return 1
    fi
    if ! tar -xzf "${staging}/${asset_name}" -C "${staging}"; then
        rm -rf "${staging}"
        printf 'go-mk-bin: could not extract %s\n' "${asset_name}" >&2
        return 1
    fi
    if [[ -L "${staging}/go-mk" || ! -f "${staging}/go-mk" ]]; then
        rm -rf "${staging}"
        printf 'go-mk-bin: release archive %s did not contain regular file go-mk\n' "${asset_name}" >&2
        return 1
    fi
    if ! chmod +x "${staging}/go-mk"; then
        rm -rf "${staging}"
        printf 'go-mk-bin: could not mark %s/go-mk executable\n' "${staging}" >&2
        return 1
    fi
    if ! engine_provides "${staging}/go-mk" "${required_command}"; then
        rm -rf "${staging}"
        printf 'go-mk-bin: the downloaded release engine does not provide %s\n' "${required_command}" >&2
        return 1
    fi
    if ! mv "${staging}/go-mk" "${output_path}"; then
        rm -rf "${staging}"
        printf 'go-mk-bin: could not install go-mk into %s\n' "${output_path}" >&2
        return 1
    fi
    rm -rf "${staging}"
    printf '%s\n' "${output_path}"
}

obtain_go_mk() {
    local required_command="$1"
    mkdir -p "$(dirname "${OUTPUT}")"
    if [[ -n "${GO_MK_BUILD_REPO:-}" ]]; then
        local tmp_path
        tmp_path=$(mktemp "${OUTPUT}.XXXXXX") || return 1
        if run_host_go go build -C "${GO_MK_BUILD_REPO}" -o "${tmp_path}" "${GO_MK_BUILD_PKG:-./cmd/go-mk}" \
            && mv "${tmp_path}" "${OUTPUT}"; then
            printf '%s\n' "${OUTPUT}"
            return 0
        fi
        rm -f "${tmp_path}"
        printf 'go-mk-bin: dev build failed; correct GO_MK_BUILD_REPO before running targets\n' >&2
        return 1
    fi
    # A symlink here is an engine some earlier version shared with every other
    # consumer on the machine. It is replaced rather than reused, whatever it
    # currently points at, so this consumer ends up owning its own binary.
    if [[ ! -L "${OUTPUT}" && -f "${OUTPUT}" && -x "${OUTPUT}" ]] \
        && engine_provides "${OUTPUT}" "${required_command}"; then
        printf '%s\n' "${OUTPUT}"
        return 0
    fi
    download_go_mk_release "${OUTPUT}" "${required_command}"
}

run_make_validation() {
    local validation_status=0
    local go_mk_bin="${GO_MK_BIN:-}"
    if [[ -z "${go_mk_bin}" ]]; then
        if go_mk_bin=$(obtain_go_mk validate-make); then
            :
        else
            validation_status=$?
        fi
    fi
    if [[ "${validation_status}" -eq 0 ]]; then
        if "${go_mk_bin}" validate-make "$@"; then
            :
        else
            validation_status=$?
        fi
    fi
    printf '\n__GO_MK_VALIDATE_EXIT_%s\n' "${validation_status}"
    return "${validation_status}"
}

if [[ "${1:-bin}" == "validate-make" ]]; then
    shift
    run_make_validation "$@"
else
    go_mk_bin=$(obtain_go_mk resolve-bin) || exit 1
    exec "${go_mk_bin}" resolve-bin "${1:-bin}"
fi
