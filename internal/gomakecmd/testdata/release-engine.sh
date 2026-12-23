#!/usr/bin/env bash
set -euo pipefail

VERSION=v-test

case "$1" in
    -flags)
        printf 'Name: provision\nName: provision-bundle\n'
        ;;
    version)
        printf 'version: %s\ncommit: test\n' "${VERSION}"
        ;;
    provision|provision-bundle)
        printf '%s %s\n' "${VERSION}" "$1"
        ;;
    *)
        exit 1
        ;;
esac
