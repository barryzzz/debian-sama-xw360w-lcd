#!/bin/sh
set -eu
project_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$project_dir"

bin="$project_dir/bin/sama-lcd"
if [ ! -x "$bin" ]; then
  if command -v go >/dev/null 2>&1; then
    mkdir -p "$project_dir/bin"
    go build -trimpath -ldflags="-s -w" -o "$bin" ./cmd/sama-lcd
  else
    echo "错误：未找到 $bin，且未安装 go 工具链" >&2
    exit 1
  fi
fi

export SAMA_LCD_ROOT="$project_dir"
exec "$bin" "$@"
