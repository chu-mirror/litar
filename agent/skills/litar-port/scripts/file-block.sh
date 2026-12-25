#!/bin/bash
# Print litar file blocks that reproduce project files byte for byte.
#
# usage: file-block.sh [-C PROJECT] [-m MODULE] [-p] PATH...
#   -C PROJECT  directory the paths are relative to (default: .)
#   -m MODULE   module path prefix for every file (e.g. Project@/app@/Tests)
#   -p          close blocks with un-exported @. instead of exported @
#
# An executable file becomes @( ... ), any other file @[ ... ].
# Binary files (containing NUL) and files ending in a lone CR are skipped
# with a warning; the exit status is 1 if any file was skipped.
set -u

project=.
mod=
close='@'
while getopts "C:m:p" opt; do
    case $opt in
        C) project=$OPTARG ;;
        m) mod=$OPTARG ;;
        p) close='@.' ;;
        *) echo "usage: $0 [-C PROJECT] [-m MODULE] [-p] PATH..." >&2; exit 2 ;;
    esac
done
shift $((OPTIND - 1))
[ $# -gt 0 ] || { echo "usage: $0 [-C PROJECT] [-m MODULE] [-p] PATH..." >&2; exit 2; }

# Double every @ that is not followed by an ASCII letter or a byte >= 128.
escape() { perl -0777 -pe 's/\@(?![A-Za-z\x80-\xff])/\@\@/g'; }

status=0
for path in "$@"; do
    file=$project/$path
    if [ ! -f "$file" ]; then
        echo "skip $path: not a regular file" >&2; status=1; continue
    fi
    if perl -0777 -ne 'exit(/\0/ ? 0 : 1)' "$file"; then
        echo "skip $path: binary" >&2; status=1; continue
    fi
    if perl -0777 -ne 'exit(/\r\z/ ? 0 : 1)' "$file"; then
        echo "skip $path: ends with a lone CR" >&2; status=1; continue
    fi
    open='@['
    [ -x "$file" ] && open='@('
    printf '%s' "$open"
    [ -n "$mod" ] && printf '%s@/' "$mod"
    printf '%s@=\n' "$(printf '%s' "$path" | escape)"
    escape < "$file"
    printf '\n%s\n' "$close"
done
exit $status
