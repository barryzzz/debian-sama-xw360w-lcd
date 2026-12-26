#!/bin/sh
set -eu
project_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$project_dir"

export PYTHONPATH="$project_dir/src${PYTHONPATH:+:$PYTHONPATH}"
exec /usr/bin/python3 -m sama_lcd.tray "$@"
