#!/usr/bin/env bash
set -eu

here=$(cd "$(dirname "$0")" && pwd)
hook=${1:-"$here/../pre-commit"}
repo=$(mktemp -d "${TMPDIR:-/tmp}/pre-commit.XXXXXXXX")
trap 'rm -rf "$repo"' EXIT
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
export GIT_CONFIG_GLOBAL=/dev/null
git init -q "$repo"
cd "$repo"

check_hook() {
    local expected=$1
    local actual=0
    "$BASH" "$hook" || actual=$?
    if [ "$actual" -ne "$expected" ]; then
        printf 'Expected hook exit %s, got %s.\n' "$expected" "$actual" >&2
        exit 1
    fi
}

mkdir -p "module one/pkg" second
cp "$here/Makefile" "module one/Makefile"
cp "$here/Makefile" second/Makefile
touch notes.txt
git add notes.txt
check_hook 0
test ! -e "module one/calls"
test ! -e second/calls

touch "module one/a.go" "module one/pkg/b.go" second/c.go
git add "module one" second
check_hook 0
test "$(cat "module one/calls")" = checked
test "$(cat second/calls)" = checked
printf 'Each module ran lint-diff once.\n'

touch "module one/fail"
check_hook 2
test "$(wc -l < "module one/calls")" -eq 2
test "$(wc -l < second/calls)" -eq 2
printf 'Both modules ran again and the hook reported the lint failure.\n'
