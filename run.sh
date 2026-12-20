#!/bin/sh
set -eu
project_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$project_dir"

py_path="$project_dir/src"
if [ -d "$project_dir/vendor/debian-deps/usr/lib/python3/dist-packages" ]; then
  py_path="$py_path:$project_dir/vendor/debian-deps/usr/lib/python3/dist-packages"
fi

if [ -d "$project_dir/vendor/debian-deps/usr/lib/x86_64-linux-gnu" ]; then
  export LD_LIBRARY_PATH="$project_dir/vendor/debian-deps/usr/lib/x86_64-linux-gnu${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
fi

export PYTHONPATH="$py_path${PYTHONPATH:+:$PYTHONPATH}"
exec "$project_dir/.venv/bin/python" -m sama_lcd.cli "$@"

