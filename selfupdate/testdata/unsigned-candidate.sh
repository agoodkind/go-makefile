#!/usr/bin/env bash
set -eu

printf 'ran' > "$SELFUPDATE_TEST_CANDIDATE_MARKER"
printf 'version: unsigned\n'
