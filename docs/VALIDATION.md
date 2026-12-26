# 发布检查 / Publication & Iteration Checks

最近验证日期 / Latest verification: 2026-12-26 (v0.2.0)

- 目标平台 / Target: Omarchy (Arch Linux) & Debian Linux; validated with the SAMA XW360W 480×480 circular screen (`chs_5inch.dev1_rom1.88`, ROM=88).
- 离线测试 / Offline & Integration tests: **37 tests passed** (1 skipped: unimported proprietary official Windows theme assets), covering:
  - CPU/GPU/RAM/RAPL power/pump sensor metrics & rolling history (`test_metrics.py`)
  - Startup HELLO retry guard, backlight init & CT21INCH wake (`test_startup.py`)
  - Logo carousel dashboard partial regions & transitions (`test_dashboard.py`, `test_animation.py`)
  - Official `.turtheme` compatibility (`test_official.py`)
  - Config schema normalization, 3 preset styles (`logo_carousel` / `dual_arc_cockpit` / `cyber_hud_grid`), DIY custom layout engine & persistence, config hot-reload watcher, local HTTP management REST/PNG APIs, asset upload, and SNI/DBusMenu tray introspection XML & ARGB icon generation (`test_iteration.py`)
- 静态与语法检查 / Static checks: `py_compile`, `node --check src/sama_lcd/web_ui/app.js`, system Python `gi.repository.Gio.DBusNodeInfo` XML parsing, and `git diff --check` all passed.
- 视觉预览验收 / Visual preview checks: 480×480 PNG offline previews verified for all 3 preset styles and DIY starter layout inside circular safe radius (`≤ 212px`).
- 本机排除内容 / Local excluded files: `config.json`, `user_data/` (saved DIY layouts & uploaded images), `.venv/`, `vendor/debian-deps/`, logs, previews, captures, and imported official theme assets are excluded via `.gitignore`.

## 复现测试 / Reproduce tests

```sh
# Omarchy / Arch Linux (.venv)
PYTHONPATH=src .venv/bin/python -m unittest discover -s tests -v
node --check src/sama_lcd/web_ui/app.js

# Debian (offline vendor/debian-deps)
PYTHONPATH=src:vendor/debian-deps/usr/lib/python3/dist-packages \
LD_LIBRARY_PATH=vendor/debian-deps/usr/lib/x86_64-linux-gnu \
.venv/bin/python -m unittest discover -s tests -v
```

These are offline unit and localhost integration tests; hardware USB behavior and
setup notes are documented in [HARDWARE](HARDWARE.md), [PROTOCOL](PROTOCOL.md),
[STAGES](STAGES.md), and [ARCHITECTURE](ARCHITECTURE.md).

## 保留运行目录 / Keep the runtime directory

`sama-xw360w-lcd.service` 与 `sama-xw360w-lcd-tray.service` 直接执行本仓库下的 `run.sh` 和 `tray.sh`，用户配置 `config.json` 与 DIY 数据 `user_data/` 也保存在仓库目录中。推送或发布仓库后请保留本地目录及 `.venv`。
