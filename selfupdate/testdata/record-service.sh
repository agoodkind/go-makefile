#!/usr/bin/env bash
set -eu

{
    printf '%s' "${0##*/}"
    printf ' %s' "$@"
    printf '\n'
} >> "$SELFUPDATE_TEST_SERVICE_LOG"
