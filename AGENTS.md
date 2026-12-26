# AGENTS.md — AI 迭代开发指南

本文件面向后续参与本项目迭代的 AI Coding Agent（Antigravity / Codex / Claude Code 等），汇总工程约束、安全红线、运行测试命令、架构边界与迭代记录，确保每次迭代安全、高效、不回归。

---

## 1. 项目定位与实机环境

- **项目**：`sama-xw360w-lcd`（v0.2.0）— 驱动 **先马 SAMA XW360W** 2.1 英寸 480×480 圆形水冷液晶屏（Turing rev C 协议，ROM=88）的 Linux 守护服务、系统托盘、本地 Web 管理控制台与 DIY 可视化编辑器。
- **目标平台**：主维护于 **Omarchy（Arch Linux / Hyprland / Quickshell）**，同时保持 **Debian 13** 兼容。
- **硬件接口**：
  - 显示口：`1d6b:0121`，序列号 `20080411`（`/dev/serial/by-id/usb-Android_Android_20080411-if00`）
  - 唤醒口：`1a86:ca21`，序列号 `CT21INCH`（`/dev/serial/by-id/usb-Turing_UsbMonitor_CT21INCH-if00`）

---

## 2. 不可违背的工程与硬件安全红线

1. **严禁绕过 USB 身份核验**：
   - 所有串口写入必须经过 `src/sama_lcd/discovery.py`（by-id + sysfs VID/PID/serial/interface 00/`cdc_acm` 校验）与 `src/sama_lcd/transport.py` 的 `ScreenSession`。
   - 严禁硬编码 `/dev/ttyACM0` / `/dev/ttyACM1`，严禁向未核验设备、水泵、风扇或固件升级端点写入数据。
2. **保护背光初始化与休眠恢复链路**：
   - `ScreenSession.wake_display()` 必须保持 `ScreenOn()` → `SetBrightness()` → `SetOrientation()` 顺序，防止冷启动或挂起恢复后黑屏（串口收图但背光灭）。
   - `HELLO` 未应答仅在 `NoHelloResponse` 时按 `HELLO_ATTEMPTS` 重试；协议格式不匹配（`ProtocolMismatch`）或设备漂移（`DeviceMismatch`）必须立即中止，不得盲目重试。
3. **严格遵守双 Python 运行时边界**：
   - `src/sama_lcd/tray.py` 通过 `tray.sh` 使用系统 `/usr/bin/python3`（含 `gi` / `GLib` / `Gio`）运行，**严禁在 `tray.py` 顶层导入 `PIL`、`numpy`、`serial` 等 `.venv` 专有依赖**。
   - `src/sama_lcd/cli.py`、`app.py`、`web_server.py` 及所有渲染模块通过 `run.sh` 使用 `.venv/bin/python` 运行，且必须保持**零新增第三方 pip 依赖**（除非用户明确批准）。
4. **保持向后兼容**：
   - 保留 `LogoDashboard`、`app.run()`、`app._run_logo_dashboard()`、`SystemMetrics` 既有构造签名与默认参数，确保旧配置 `config.json` 与已有测试无痛兼容。
   - 传感器缺失时必须渲染为 `--`，不得伪造 `0°C` 或 `0%`。
5. **圆形屏幕安全区**：
   - 480×480 画布为圆形物理裁切，中心 `(240, 240)`，外圈表圈半径约 `226px`，有效文字/卡片安全半径控制在 `≤ 212px` 内；新增或修改视觉布局后**必须用 `./run.sh preview` 渲染 PNG 并肉眼/视觉工具检查**。

---

## 3. 核心开发与验证命令

改动代码后，交付前请按以下顺序验证：

```sh
# 1. 运行全量离线单元测试与 HTTP/托盘集成测试（当前应 37 tests OK, 1 skipped）
PYTHONPATH=src .venv/bin/python -m unittest discover -s tests -v

# 2. 校验前端 JS 与全部 Python 模块语法
node --check src/sama_lcd/web_ui/app.js
.venv/bin/python -m py_compile src/sama_lcd/*.py tests/*.py

# 3. 校验系统 Python 下的托盘模块与 D-Bus Introspection XML
PYTHONPATH=src /usr/bin/python3 -c "
import gi; gi.require_version('Gio', '2.0')
from gi.repository import Gio
from sama_lcd.tray import SNI_INTROSPECTION_XML, DBUSMENU_INTROSPECTION_XML, build_icon_pixmaps
Gio.DBusNodeInfo.new_for_xml(SNI_INTROSPECTION_XML)
Gio.DBusNodeInfo.new_for_xml(DBUSMENU_INTROSPECTION_XML)
assert len(build_icon_pixmaps('active')) == 2
print('tray ok')
"

# 4. 离线视觉预览 3 套预置样式与 DIY 模板（不写串口）
./run.sh preview --style logo_carousel --cpu-load 42 --cpu-temp 54 --gpu-load 68 --gpu-temp 58 --output /tmp/p1.png
./run.sh preview --style dual_arc_cockpit --cpu-load 42 --cpu-temp 54 --gpu-load 68 --gpu-temp 58 --output /tmp/p2.png
./run.sh preview --style cyber_hud_grid --cpu-load 42 --cpu-temp 54 --gpu-load 68 --gpu-temp 58 --output /tmp/p3.png
./run.sh preview --style custom --cpu-load 42 --cpu-temp 54 --gpu-load 68 --gpu-temp 58 --output /tmp/p4.png
```

---

## 4. 关键模块速览与扩展入口

| 任务类型 | 优先阅读文件 | 关键说明 |
| --- | --- | --- |
| 修改配置项 / 启动参数 | `src/sama_lcd/config.py`、`app.py`、`cli.py` | 新配置需加默认值与范围裁剪；热重载由 `app._ConfigWatcher` 处理 |
| 新增/修改系统指标 | `src/sama_lcd/metrics.py` | 扩展 `SystemMetrics` 可选字段，避免破坏旧调用 |
| 调整/新增预置样式 | `src/sama_lcd/styles.py`、`dashboard.py` | `logo_carousel` 走局部刷新优化；其余预设走全帧变化去重 (`frame_key`) |
| 扩展 DIY 编辑器能力 | `src/sama_lcd/diy.py`、`web_ui/app.js` | 前后端共享 JSON Schema；预览由 `POST /api/preview/custom` 服务端渲染 |
| 修改管理后台接口 | `src/sama_lcd/web_server.py`、`service_ctl.py` | 仅绑定 `127.0.0.1`；上传资产校验文件大小与路径穿越 |
| 调整托盘图标/菜单 | `src/sama_lcd/tray.py` | 必须设置 `ItemIsMenu = False` 确保左键触发 `Activate` 打开管理页 |

详细架构与 API 定义见 [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)。

---

## 5. Git 卫生约定

以下本机运行文件**必须保持在 `.gitignore` 中，不要提交到仓库**：
- `config.json`、`.config-*.json`（个人运行配置，模板放 `config.example.json`）
- `user_data/`（个人 DIY 布局 JSON 与上传图片素材）
- `.venv/`、`vendor/debian-deps/`、`log.log`、`preview*.png`、`assets/themes/official/`

---

## 6. 迭代历史与后续演进方向

### 已完成迭代
- **v0.1.0 (2026-10-22 ~ 2026-12-21)**：Debian 初始驱动 → Omarchy/Arch 适配 → `LogoDashboard` ~17.6 FPS 局部刷新 → `CT21INCH` 休眠唤醒与背光点亮修复。
- **v0.2.0 (2026-12-26)**：
  - 新增 `StatusNotifierItem` + `DBusMenu` 系统托盘服务（左键打开管理页面，右键快捷切样式与控服务）。
  - 新增零依赖本地 Web 管理控制台（刷新间隔/FPS/亮度/方向/启动延迟/休眠唤醒/日志级别/systemd 启停与自启/日志查看）。
  - 新增 3 套风格迥异的预置样式（`logo_carousel` / `dual_arc_cockpit` / `cyber_hud_grid`）与 `config.json` 实时热重载。
  - 新增可视化 DIY 编辑器（480×480 拖拽排版、8 类组件、自定义背景与表圈、模拟负载滑块、JSON 导入导出）。

### 后续可选迭代建议（Backlog）
1. **局部刷新扩展到更多样式**：为 `dual_arc_cockpit`、`cyber_hud_grid` 和自定义 DIY 增加脏矩形（dirty-rect）局部刷新支持，进一步降低高刷新率下的 USB 带宽占用。
2. **DIY 动画与动态 GIF/WebP 支持**：允许 DIY 的 `image` 组件播放多帧 GIF/WebP 或为自定义 Logo 开启扫光动画。
3. **多页 DIY 轮播**：支持在自定义模式下勾选多个已保存的 DIY 布局按 `slide_seconds` 自动轮播。
4. **告警联动与屏幕息屏计划**：高温阈值闪烁警示、夜间低亮度/自动息屏计划（联动桌面空闲状态 `hypridle` / `logind`）。
5. **Omarchy 主题配色自动同步**：可选读取 `~/.config/omarchy/current/theme/colors.toml`，让预置样式与 DIY 模板一键跟随系统主题换色。
