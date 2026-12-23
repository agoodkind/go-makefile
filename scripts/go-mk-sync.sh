#!/usr/bin/env bash
set -euo pipefail

OUTPUT="${_GO_MK_ROOT:-${GO_MK_ROOT:-$(pwd)}}/.make/go-mk"
if [[ "${OUTPUT}" != /* ]]; then
    OUTPUT="$(pwd)/${OUTPUT}"
fi

obtain_go_mk() {
    if [[ -x "${OUTPUT}" ]]; then
        printf '%s\n' "${OUTPUT}"
        return 0
    fi
    if [[ -n "${GO_MK_BUILD_REPO:-${GO_MK_DEV_DIR:-}}" ]]; then
        local repo="${GO_MK_BUILD_REPO:-${GO_MK_DEV_DIR}}"
        mkdir -p "$(dirname "${OUTPUT}")"
        local tmp_path
        tmp_path=$(mktemp "${OUTPUT}.XXXXXX") || return 1
        if ! go build -C "${repo}" -o "${tmp_path}" "${GO_MK_BUILD_PKG:-./cmd/go-mk}"; then
            rm -f "${tmp_path}"
            return 1
        fi
        mv "${tmp_path}" "${OUTPUT}"
        printf '%s\n' "${OUTPUT}"
        return 0
    fi
    printf 'go-mk-sync: go-mk engine is missing; run a parse first\n' >&2
    return 1
}

# Keep declared modules even when a later build step creates their go.mod.
prune_workspace() {
    local use_path
    local declared_paths="$1"
    local paths
    paths=$(go work edit -json | sed -n 's/^.*"DiskPath": "\(.*\)".*$/\1/p')
    while IFS= read -r use_path; do
        if [[ -z "${use_path}" || -f "${use_path}/go.mod" ]]; then
            continue
        fi
        if [[ " ${declared_paths} " == *" ${use_path#./} "* ]]; then
            continue
        fi
        echo "go-mk-workspace: dropping ${use_path} from go.work because it does not have a go.mod"
        go work edit -dropuse="${use_path}"
    done <<<"${paths}"
}

# A parent workspace can exclude a nested checkout. Never edit the parent file.
sync_workspace() {
    local workspace="${PWD}/go.work"
    local declared_paths="${GO_MK_WORKSPACE_USE:-}"
    local -a modules
    local inherited

    if [[ -f "${workspace}" ]]; then
        GOWORK="${workspace}" prune_workspace "${declared_paths}"
        return
    fi

    if [[ -n "${declared_paths}" ]]; then
        read -r -a modules <<<"${declared_paths}"
        echo "go-mk-workspace: creating go.work (use ${declared_paths})"
        GOWORK="${workspace}" go work init "${modules[@]}"
        return
    fi

    inherited=$(go env GOWORK)
    if [[ -z "${inherited}" || "${inherited}" == off || "${inherited}" == "${PWD}/"* ]]; then
        return
    fi
    if go list ./... >/dev/null; then
        return
    fi
    if [[ -n "${GO_MK_WORKSPACE_NO_AUTOSHADOW:-}" ]]; then
        echo "go-mk-workspace: inherited go.work at ${inherited} does not cover this module; run 'go work init .' or set GOWORK=off"
        return
    fi

    echo "go-mk-workspace: shadowing inherited go.work (${inherited}) with local 'go work init .'"
    GOWORK="${workspace}" go work init .
}

command_name="${1:-}"
case "${command_name}" in
    workspace)
        sync_workspace
        ;;
    update)
        go_mk_bin=$(obtain_go_mk)
        exec "${go_mk_bin}" provision
        ;;
    smoke-fetch)
        go_mk_bin=$(obtain_go_mk)
        kept=$(mktemp "${TMPDIR:-/tmp}/go-mk-smoke.XXXXXXXX") || exit 1
        cp "${go_mk_bin}" "${kept}"
        chmod +x "${kept}"
        rm -rf .make
        mkdir -p .make
        cp "${kept}" "${OUTPUT}"
        chmod +x "${OUTPUT}"
        rm -f "${kept}"
        exec "${OUTPUT}" provision
        ;;
    *)
        printf "go-mk-sync: unknown command %s\n" "${command_name}"
        exit 2
        ;;
esac
