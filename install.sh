#!/usr/bin/env bash
# shellcheck shell=bash
set -euo pipefail

readonly GO_MK_REPO="agoodkind/go-makefile"
readonly GO_MK_RELEASES_URL="https://github.com/${GO_MK_REPO}/releases"
readonly GO_MK_API_RELEASES_URL="https://api.github.com/repos/${GO_MK_REPO}/releases?per_page=20"
readonly GH_AUTH_REQUIRED=4

usage() {
    printf 'usage: install.sh --repo OWNER/NAME --binary NAME [--darwin-image NAME] [--bin-dir DIR] [--version TAG] [--require-attestation] [-- <post-install args...>]\n' >&2
}

fail() {
    printf 'install.sh: %s\n' "$1" >&2
    exit 1
}

detect_os() {
    local kernel_name
    kernel_name="$(uname -s)"
    case "$kernel_name" in
        Darwin)
            printf 'darwin\n'
            ;;
        Linux)
            printf 'linux\n'
            ;;
        *)
            fail "unsupported operating system: ${kernel_name}"
            ;;
    esac
}

detect_arch() {
    local machine_name
    machine_name="$(uname -m)"
    case "$machine_name" in
        arm64 | aarch64)
            printf 'arm64\n'
            ;;
        x86_64 | amd64)
            printf 'amd64\n'
            ;;
        *)
            fail "unsupported architecture: ${machine_name}"
            ;;
    esac
}

download_file() {
    local url="$1"
    local output_path="$2"
    if [[ -n "${GITHUB_TOKEN-}" ]]; then
        curl -fsSL --header @- -o "$output_path" "$url" <<<"Authorization: Bearer $GITHUB_TOKEN"
    else
        curl -fsSL -o "$output_path" "$url"
    fi
}

parse_latest_go_mk_tag_from_json() {
    local line
    local tag=""
    local tag_regex='"tag_name"[[:space:]]*:[[:space:]]*"([^"]+)"'
    local draft_regex='"draft"[[:space:]]*:[[:space:]]*false'
    while IFS= read -r line; do
        if [[ "$line" =~ $tag_regex ]]; then
            tag="${BASH_REMATCH[1]}"
        fi
        if [[ "$line" =~ $draft_regex && -n "$tag" ]]; then
            printf '%s\n' "$tag"
            return 0
        fi
        if [[ "$line" == *'}'* ]]; then
            tag=""
        fi
    done
    fail "could not resolve latest ${GO_MK_REPO} release"
}

resolve_latest_go_mk_tag() {
    local releases="$TMP_DIR/releases.json"
    local status
    if command -v gh >/dev/null; then
        if gh release list --repo "$GO_MK_REPO" --exclude-drafts --limit 1 \
            --json tagName --jq '.[0].tagName' >"$TMP_DIR/tag" 2>"$TMP_DIR/gh-error"; then
            VERIFICATION=release
            return
        else
            status=$?
            if ((status != GH_AUTH_REQUIRED)); then
                cat "$TMP_DIR/gh-error" >&2
                fail "gh release list exited with status ${status}"
            fi
            printf 'GitHub CLI is signed out. Checking the public build attestation.\n' >&2
            VERIFICATION=bundle
        fi
    elif [[ "$REQUIRE_ATTESTATION" == "1" ]]; then
        fail "install GitHub CLI to verify the bootstrap attestation"
    else
        printf 'GitHub CLI is missing. Checking the bootstrap checksum only.\n' >&2
        VERIFICATION=checksum
    fi

    download_file "$GO_MK_API_RELEASES_URL" "$releases"
    if command -v jq >/dev/null; then
        jq -er '[.[] | select(.draft == false)][0].tag_name // empty' "$releases" >"$TMP_DIR/tag"
    else
        parse_latest_go_mk_tag_from_json <"$releases" >"$TMP_DIR/tag"
    fi
}

compute_sha256() {
    local path="$1"
    local digest
    if command -v sha256sum >/dev/null; then
        read -r digest _ < <(sha256sum "$path")
        printf '%s\n' "$digest"
        return
    fi
    if command -v shasum >/dev/null; then
        read -r digest _ < <(shasum -a 256 "$path")
        printf '%s\n' "$digest"
        return
    fi
    fail "sha256sum or shasum is required for checksum fallback"
}

checksum_for_asset() {
    local checksums_path="$1"
    local asset_name="$2"
    local digest
    local name
    while read -r digest name; do
        if [[ "$name" == "$asset_name" ]]; then
            printf '%s\n' "$digest"
            return
        fi
    done <"$checksums_path"
    fail "checksums.txt did not include ${asset_name}"
}

verify_checksum() {
    local checksums_path="$1"
    local asset_path="$2"
    local asset_name="$3"
    local expected_digest
    local actual_digest
    expected_digest="$(checksum_for_asset "$checksums_path" "$asset_name")"
    actual_digest="$(compute_sha256 "$asset_path")"
    if [[ "$expected_digest" != "$actual_digest" ]]; then
        fail "checksum mismatch for ${asset_name}"
    fi
    printf 'verified checksum: %s\n' "$asset_name" >&2
}

verify_public_bundle() {
    local tag="$1"
    local tarball_path="$2"
    local asset_name="$3"
    local bundle_path="${tarball_path}.sigstore.json"
    local commit

    curl -fsSL -H 'Accept: application/vnd.github.sha' -w '\n' \
        "https://api.github.com/repos/${GO_MK_REPO}/commits/${tag}" >"$TMP_DIR/commit"
    if ! read -r commit <"$TMP_DIR/commit"; then
        fail "GitHub returned an empty commit for ${tag}"
    fi
    if [[ ! "$commit" =~ ^[0-9a-f]{40}$ ]]; then
        fail "GitHub returned an invalid commit for ${tag}"
    fi

    download_file "${GO_MK_RELEASES_URL}/download/${tag}/${asset_name}.sigstore.json" "$bundle_path"
    gh attestation verify "$tarball_path" \
        --repo "$GO_MK_REPO" \
        --bundle "$bundle_path" \
        --cert-identity "https://github.com/${GO_MK_REPO}/.github/workflows/_package.yml@refs/heads/main" \
        --source-ref refs/heads/main \
        --source-digest "$commit"
    printf 'verified build attestation: %s (%s)\n' "$asset_name" "$tag" >&2
}

verify_go_mk_install_asset() {
    local tag="$1"
    local tarball_path="$2"
    local checksums_path="$3"
    local asset_name="$4"

    case "$VERIFICATION" in
        release)
            gh release verify-asset "$tag" "$tarball_path" --repo "$GO_MK_REPO"
            ;;
        bundle)
            verify_checksum "$checksums_path" "$tarball_path" "$asset_name"
            verify_public_bundle "$tag" "$tarball_path" "$asset_name"
            ;;
        checksum)
            verify_checksum "$checksums_path" "$tarball_path" "$asset_name"
            ;;
        *) fail "unknown installer verification method" ;;
    esac
}

require_value() {
    if (($# < 2)); then
        fail "$1 requires a value"
    fi
    if [[ -z "$2" ]]; then
        fail "$1 requires a nonempty value"
    fi
}

REPO=""
DARWIN_IMAGE=""
BINARY=""
VERSION=""
REQUIRE_ATTESTATION="0"
POST_INSTALL_ARGS=()

if [[ -n "${XDG_BIN_HOME-}" ]]; then
    BIN_DIR="$XDG_BIN_HOME"
else
    BIN_DIR="$HOME/.local/bin"
fi

while (($# > 0)); do
    case "$1" in
        --repo)
            require_value "$@"
            REPO="$2"
            shift 2
            ;;
        --binary)
            require_value "$@"
            BINARY="$2"
            shift 2
            ;;
        --darwin-image)
            require_value "$@"
            DARWIN_IMAGE="$2"
            shift 2
            ;;
        --bin-dir)
            require_value "$@"
            BIN_DIR="$2"
            shift 2
            ;;
        --version)
            require_value "$@"
            VERSION="$2"
            shift 2
            ;;
        --require-attestation)
            REQUIRE_ATTESTATION="1"
            shift
            ;;
        --)
            shift
            POST_INSTALL_ARGS=("$@")
            break
            ;;
        -h | --help)
            usage
            exit 0
            ;;
        *)
            usage
            fail "unknown argument: $1"
            ;;
    esac
done

if [[ -z "$REPO" ]]; then
    fail "--repo is required"
fi
if [[ -z "$BINARY" ]]; then
    fail "--binary is required"
fi

INSTALL_PATH="${BIN_DIR}/${BINARY}"
RECEIPT_PATH="${BIN_DIR}/.${BINARY}.release"

# The digest forces a reinstall when a self-update or manual copy replaced the binary.
if [[ -n "$VERSION" && -x "$INSTALL_PATH" && -f "$RECEIPT_PATH" ]]; then
    INSTALLED_DIGEST="$(compute_sha256 "$INSTALL_PATH")"
    if [[ "$(<"$RECEIPT_PATH")" == "${REPO} ${VERSION} ${INSTALLED_DIGEST}" ]]; then
        printf 'already installed: %s\ntag: %s\n' "$INSTALL_PATH" "$VERSION"
        if ((${#POST_INSTALL_ARGS[@]} > 0)); then
            exec "$INSTALL_PATH" "${POST_INSTALL_ARGS[@]}"
        fi
        exit 0
    fi
fi

TMP_DIR="$(mktemp -d)"
cleanup() {
    rm -rf "$TMP_DIR"
}
trap cleanup EXIT

OS_NAME="$(detect_os)"
ARCH_NAME="$(detect_arch)"
resolve_latest_go_mk_tag
if ! read -r GO_MK_TAG <"$TMP_DIR/tag"; then
    fail "GitHub did not return a release tag for ${GO_MK_REPO}"
fi
if [[ -z "$GO_MK_TAG" ]]; then
    fail "GitHub returned an empty release tag for ${GO_MK_REPO}"
fi
GO_MK_INSTALL_ASSET="go-mk-install_${OS_NAME}_${ARCH_NAME}.tar.gz"
GO_MK_INSTALL_TARBALL="${TMP_DIR}/${GO_MK_INSTALL_ASSET}"
CHECKSUMS_PATH="${TMP_DIR}/checksums.txt"

download_file "${GO_MK_RELEASES_URL}/download/${GO_MK_TAG}/${GO_MK_INSTALL_ASSET}" "$GO_MK_INSTALL_TARBALL"
download_file "${GO_MK_RELEASES_URL}/download/${GO_MK_TAG}/checksums.txt" "$CHECKSUMS_PATH"
verify_go_mk_install_asset "$GO_MK_TAG" "$GO_MK_INSTALL_TARBALL" "$CHECKSUMS_PATH" "$GO_MK_INSTALL_ASSET"

tar -xzf "$GO_MK_INSTALL_TARBALL" -C "$TMP_DIR"
GO_MK_INSTALL_BIN="${TMP_DIR}/go-mk-install"
if [[ ! -x "$GO_MK_INSTALL_BIN" ]]; then
    fail "extracted archive did not contain executable go-mk-install"
fi

INSTALL_ARGS=(
    --repo "$REPO"
    --binary "$BINARY"
    --bin-dir "$BIN_DIR"
)
if [[ -n "$VERSION" ]]; then
    INSTALL_ARGS+=(--version "$VERSION")
fi
if [[ -n "$DARWIN_IMAGE" ]]; then
    INSTALL_ARGS+=(--darwin-image "$DARWIN_IMAGE")
fi
if ((${#POST_INSTALL_ARGS[@]} > 0)); then
    INSTALL_ARGS+=(--)
    INSTALL_ARGS+=("${POST_INSTALL_ARGS[@]}")
fi

"$GO_MK_INSTALL_BIN" "${INSTALL_ARGS[@]}"

if [[ -n "$VERSION" ]]; then
    INSTALLED_DIGEST="$(compute_sha256 "$INSTALL_PATH")"
    printf '%s %s %s\n' "$REPO" "$VERSION" "$INSTALLED_DIGEST" >"$RECEIPT_PATH"
fi
