#!/usr/bin/env bash
# Runs the console checks against a deployed console with the password
# account. The password comes only from a file the caller owns (mode 600);
# it is never an argument, an environment value in the shell, or printed.
set -euo pipefail
file="${CONSOLE_PASSWORD_FILE:?set CONSOLE_PASSWORD_FILE to a mode-600 file holding the password}"
[ -f "$file" ] || { echo "no such file: $file" >&2; exit 2; }
if [ "$(uname)" = Darwin ]; then mode="$(stat -f %Lp "$file")"; else mode="$(stat -c %a "$file")"; fi
[ "$mode" = "600" ] || { echo "$file must be mode 600 (is $mode)" >&2; exit 2; }
file="$(cd "$(dirname "$file")" && pwd)/$(basename "$file")"
cd "$(dirname "$0")/.."
unset CONSOLE_PASSWORD
export CONSOLE_URL="${CONSOLE_URL:-http://127.0.0.1:8080}" CONSOLE_PASSWORD_FILE="$file"
exec pnpm exec playwright test --reporter=list "$@"
