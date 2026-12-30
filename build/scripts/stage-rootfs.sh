#!/bin/sh
# Copies installed deb packages into a root filesystem, then adds the packages owning the shared libraries that
# any program or library in the root links.
#   stage-rootfs.sh <root> <package>...
# Every staged package gets a dpkg status entry in <root>/var/lib/dpkg/status.d, so image scanners still see it.
# Libraries that are only dlopen()ed are not found; they must be in <root> already or be passed as packages.

set -eu

root=$1
shift

status="${root}/var/lib/dpkg/status.d"
mkdir -p "${status}"

# stage copies the files of one package, keeping symlinks, ownership and modes
stage() {
    name=${1%%:*}
    [ -f "${status}/${name}" ] && return 0
    dpkg-query -L "$1" | while IFS= read -r f; do
        case "$f" in
        /usr/share/doc/*/copyright) ;;
        /usr/share/doc/* | /usr/share/man/* | /usr/share/lintian/*) continue ;;
        esac
        # never replace what is already there, e.g. the /lib symlink from base-files
        if [ -e "${root}${f}" ] || [ -L "${root}${f}" ]; then
            continue
        fi
        if [ -d "$f" ] && [ ! -L "$f" ]; then
            mkdir -p "${root}${f}"
        elif [ -e "$f" ] || [ -L "$f" ]; then
            cp -a --parents "$f" "${root}"
        fi
    done
    dpkg-query -s "$1" >"${status}/${name}"
    echo "stage-rootfs: staged ${name}" >&2
}

for pkg in "$@"; do
    stage "${pkg}"
done

# ldd resolves libraries against this system, transitively, so one pass finds everything the root needs
find "${root}" -type f \( -name '*.so*' -o -perm -u+x \) | while IFS= read -r f; do
    ldd "$f" 2>/dev/null | awk -v f="$f" '
        $2 == "=>" && $3 ~ /^\// { print $3 }
        $2 == "=>" && $3 == "not" { print "missing " $1 " for " f }' || true
done | sort -u | while IFS= read -r lib; do
    case "${lib}" in
    missing*)
        echo "stage-rootfs: ${lib}" >&2
        exit 1
        ;;
    esac
    if [ -e "${root}${lib}" ]; then
        continue
    fi
    owner=$(dpkg-query -S "$(readlink -f "${lib}")" | head -n 1 | sed 's/[,:] .*//')
    if [ -z "${owner}" ]; then
        echo "stage-rootfs: no package owns ${lib}" >&2
        exit 1
    fi
    stage "${owner}"
    if [ ! -e "${root}${lib}" ]; then
        echo "stage-rootfs: ${owner} did not provide ${lib}" >&2
        exit 1
    fi
done
