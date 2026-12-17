#!/bin/sh
cd "$1" || exit 1
ls -t -- *.log 2>/dev/null | tail -n +4 | while IFS= read -r f; do rm -f -- "$f"; done
