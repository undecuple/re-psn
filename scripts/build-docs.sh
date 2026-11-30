#!/bin/sh
set -eu

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
    printf 'Usage: %s OUTPUT_DIRECTORY\n' "$0" >&2
    exit 1
fi

if ! command -v doxygen >/dev/null 2>&1; then
    printf '%s\n' 'doxygen is required to build the documentation.' >&2
    exit 1
fi

# Resolve existing ancestors first so symlinks cannot hide an in-tree path.
resolve_output_dir() (
    if [ -d "$1" ]; then
        CDPATH= cd -P "$1" && pwd -P
        return
    fi
    if [ -e "$1" ] || [ -L "$1" ]; then
        return 1
    fi

    parent=${1%/*}
    parent=$(resolve_output_dir "${parent:-/}") || return 1
    case ${1##*/} in
        ''|.) printf '%s\n' "$parent" ;;
        ..) return 1 ;;
        *) printf '%s/%s\n' "${parent%/}" "${1##*/}" ;;
    esac
)

repo_dir=$(CDPATH= cd -P "$(dirname "$0")/.." && pwd -P)
case $1 in
    /*) output=$1 ;;
    *) output=$(pwd -P)/$1 ;;
esac

if ! output=$(resolve_output_dir "$output"); then
    printf '%s\n' 'Cannot resolve the documentation output directory.' >&2
    exit 1
fi
# Doxygen expands $(NAME) inside a path it is given, so a directory name holding one would not be the directory checked below.
case $output in
    *'$'*)
        printf '%s\n' 'The documentation output directory must not contain a dollar sign.' >&2
        exit 1 ;;
esac
case $output in
    "$repo_dir"|"$repo_dir"/*)
        printf '%s\n' 'The documentation output directory must be outside the repository.' >&2
        exit 1 ;;
esac

doxygen --version
mkdir -p "$output"
cd "$repo_dir"
RE_PSN_DOCS_VERSION=$(cat VERSION)
RE_PSN_DOCS_OUTPUT=$output
export RE_PSN_DOCS_VERSION RE_PSN_DOCS_OUTPUT
exec doxygen docs/Doxyfile
