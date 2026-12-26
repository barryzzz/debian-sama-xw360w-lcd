# AGENTS.md — AI 迭代开发指南

本文件面向后续参与本项目迭代的 AI Coding Agent（Antigravity / Codex / Claude Code 等），汇总工程约束、安全红线、运行测试命令、架构边界与迭代记录，确保每次迭代安全、高效、不回归。

---

## 1. 项目定位与实机环境

- **项目**：`sama-xw360w-lcd`（v0.3.0-go）— 驱动 **先马 SAMA XW360W** 2.1 英寸 480×480 圆形水冷液晶屏（Turing rev C 协议，ROM=88）的 **纯 Go 单二进制核心服务 + 纯 Go D-Bus 系统托盘 + 原生静态 Web 管理控制台 / DIY 编辑器**。
- **目标平台**：主维护于 **Omarchy（Arch Linux / Hyprland / Quickshell）**，同时保持 **Debian 13** 兼容。
- **硬件接口**：
  - 显示口：`1d6b:0121`，序列号 `20080411`（`/dev/serial/by-id/usb-Android_Android_20080411-if00`）
  - 唤醒口：`1a86:ca21`，序列号 `CT21INCH`（`/dev/serial/by-id/usb-Turing_UsbMonitor_CT21INCH-if00`）

---

## 2. 不可违背的工程与硬件安全红线

1. **严禁绕过 USB 身份核验**：
   - 所有串口写入必须经过 `internal/discovery/discovery.go`（by-id + sysfs VID/PID/serial/interface 00/`cdc_acm` 校验）与 `internal/transport/revc.go` 的 `ScreenSession`（每帧前校验 `fstat rdev`）。
   - 严禁硬编码 `/dev/ttyACM0` / `/dev/ttyACM1`，严禁向未核验设备、水泵、风扇或固件升级端点写入数据。
2. **保护背光初始化与休眠恢复链路**：
   - `ScreenSession.WakeDisplay()` 必须保持 `ScreenOn()`（`STOP_VIDEO` + `STOP_MEDIA`）→ `SetBrightness()` → `SetOrientation()` 顺序，防止冷启动或挂起恢复后黑屏（串口收图但背光灭）。
   - `HELLO` 未应答仅在 `ErrNoHelloResponse` 时按 `HelloAttempts` 重试；协议格式不匹配（`ErrProtocolMismatch`）或设备漂移（`ErrDeviceMismatch`）必须立即中止，不得盲目重试。
3. **保持低内存与零额外依赖边界**：
   - **Go 单二进制**：`cmd/sama-lcd/` + `internal/*` 编译为 `bin/sama-lcd`（由 `run.sh` 与 `tray.sh` 执行），仅依赖 `golang.org/x/image`、`golang.org/x/sys`、`github.com/godbus/dbus/v5`（纯 Go，零 CGO）。
   - **渲染与串口发送零稳态分配**：`ScreenSession` 复用 `cmdBuf`/`rawBuf`/`txBuf`，预设渲染器复用工作画布，维持 `run` 独占 ~6 MB、`tray` 独占 ~3 MB、`web` 闲置 0 MB（页面 `Super+W` 关闭 3 秒 / 空闲 30 秒自动退出）。
   - **Web 前端零构建**：`web_ui/` 为纯原生 HTML/CSS/JS，由 `internal/web` 直接托管，不引入 npm/webpack/框架构建链路。
4. **保持配置兼容与安全展示**：
   - `internal/config` 必须兼容旧版 `config.json` 字段并安全裁剪非法范围值。
   - 传感器缺失时必须渲染为 `--`，不得伪造 `0°C` 或 `0%`。
5. **圆形屏幕安全区**：
   - 480×480 画布为圆形物理裁切，中心 `(240, 240)`，外圈表圈半径约 `226px`，有效文字/卡片安全半径控制在 `≤ 212px` 内；新增或修改视觉布局后**必须用 `./run.sh preview` 渲染 PNG 并目视检查**。

---

## 3. 核心开发与验证命令

改动代码后，交付前请按以下顺序验证：

```sh
# 1. 编译 Go 二进制、运行全部 Go 单元测试与前端 JS / Shell 语法校验
make verify

# 2. 离线视觉预览 3 套预置样式与 DIY 模板（不写串口）
./run.sh preview --style logo_carousel --cpu-load 42 --cpu-temp 54 --gpu-load 68 --gpu-temp 58 --output /tmp/p1.png
./run.sh preview --style dual_arc_cockpit --cpu-load 42 --cpu-temp 54 --gpu-load 68 --gpu-temp 58 --output /tmp/p2.png
./run.sh preview --style cyber_hud_grid --cpu-load 42 --cpu-temp 54 --gpu-load 68 --gpu-temp 58 --output /tmp/p3.png
./run.sh preview --style custom --cpu-load 42 --cpu-temp 54 --gpu-load 68 --gpu-temp 58 --output /tmp/p4.png

# 3. 检查 Git 空白与代码卫生
git diff --check
```

---

## 4. 关键模块速览与扩展入口

| 任务类型 | 优先阅读文件 | 关键说明 |
| --- | --- | --- |
| 修改配置项 / 启动参数 | `internal/config/config.go`、`internal/daemon/daemon.go`、`cmd/sama-lcd/main.go` | 新配置需加默认值与范围裁剪；热重载由 `configWatcher` 处理 |
| 新增/修改系统指标 | `internal/metrics/metrics.go` | 扩展 `SystemMetrics` 可选指针字段，保持 JSON 向后兼容 |
| 调整/新增预置样式 | `internal/render/presets.go`、`internal/render/logo_dashboard.go` | `logo_carousel` 走局部刷新优化；其余预设走全帧去重 (`FrameKey`) 并复用 `work` 画布 |
| 扩展 DIY 编辑器能力 | `internal/render/diy.go`、`web_ui/app.js`、`web_ui/index.html` | 前后端共享 JSON Schema；预览由 `POST /api/preview/custom` 服务端渲染 |
| 修改管理后台接口 | `internal/web/server.go`、`internal/service/service.go` | 仅绑定 `127.0.0.1`；上传资产校验文件大小与路径穿越；维护 `ui-closed` 3s 自动退出 |
| 调整托盘图标/菜单 | `internal/tray/tray.go` | 必须保持 `ItemIsMenu = false` 确保左键触发 `Activate` 按需拉起管理页 |
| 修改串口协议 | `internal/transport/serial_linux.go`、`internal/transport/revc.go` | 严禁跳过 `discovery.Inspect()` 与 `rdev` 校验；保持零分配缓冲复用 |

详细架构与 API 定义见 [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)。

---

## 5. Git 卫生约定

以下本机运行文件**必须保持在 `.gitignore` 中，不要提交到仓库**：
- `bin/`（编译产物 `bin/sama-lcd`）
- `config.json`、`.config-*.json`（个人运行配置，模板放 `config.example.json`）
- `user_data/`（个人 DIY 布局 JSON 与上传图片素材）
- `log.log`、`preview*.png`、`assets/themes/official/`

---

## 6. 迭代历史与后续演进方向

### 已完成迭代
- **v0.1.0 (2026-10-22 ~ 2026-12-21)**：Debian 初始驱动 → Omarchy/Arch 适配 → `LogoDashboard` ~17.6 FPS 局部刷新 → `CT21INCH` 休眠唤醒与背光点亮修复。
- **v0.2.0 (2026-12-26)**：新增系统托盘、本地 Web 管理控制台、3 套预置样式（`logo_carousel` / `dual_arc_cockpit` / `cyber_hud_grid`）、配置热重载与可视化 DIY 编辑器。
- **v0.3.0 (2026-12-26)**：
  - 使用 **Go 1.27** 重写全部核心服务与系统托盘（`cmd/sama-lcd` + `internal/*`），彻底移除废弃 Python 代码与依赖，将前端静态界面迁至顶层 `web_ui/`。
  - 零分配串口帧编码、紧凑字体与运行时内存调优、按需拉起管理后台（`Super+W` 关闭 3 秒 / 空闲 30 秒自动退出）：`run` 独占 6.0 MB（cgroup 7.5 MB）、`tray` 独占 2.9 MB（cgroup 3.5 MB）、`web` 闲置 0 MB，总物理占用 PSS 18.5 MB（较 Python v0.2.0 ~156 MB 大幅下降）。

### 后续可选迭代建议（Backlog）
1. **进一步降低托盘 RSS 展示值**：拆分独立极简 `cmd/sama-lcd-tray` 二进制（不链接 `net/http` 与 `x/image`），或提供 `run`+`tray` 单进程合并模式。
2. **局部刷新扩展到更多样式**：为 `dual_arc_cockpit`、`cyber_hud_grid` 和自定义 DIY 增加脏矩形（dirty-rect）局部刷新支持，进一步降低高刷新率下的 USB 带宽占用。
3. **DIY 动画与动态 GIF/WebP 支持**：允许 DIY 的 `image` 组件播放多帧 GIF/WebP 或为自定义 Logo 开启扫光动画。
4. **多页 DIY 轮播**：支持在自定义模式下勾选多个已保存的 DIY 布局按 `slide_seconds` 自动轮播。
5. **告警联动与屏幕息屏计划**：高温阈值闪烁警示、夜间低亮度/自动息屏计划（联动桌面空闲状态 `hypridle` / `logind`）。
6. **Omarchy 主题配色自动同步**：可选读取 `~/.config/omarchy/current/theme/colors.toml`，让预置样式与 DIY 模板一键跟随系统主题换色。
