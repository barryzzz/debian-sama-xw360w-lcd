# SAMA XW360W LCD (Omarchy / Arch & Debian) / 先马 CPU 水冷屏应用

[中文说明](#中文说明) · [Omarchy 适配说明](#omarchy-适配说明) · [English](#english) · [本地运行 / Local run](#本地运行)

## 中文说明

**用于在 Linux（Omarchy / Arch Linux 与 Debian）下驱动先马 SAMA XW360W CPU 水冷 480×480 液晶圆屏的 Python 应用。**
本仓库基于上游 [caoddgao/debian-sama-xw360w-lcd](https://github.com/caoddgao/debian-sama-xw360w-lcd) 扩展，已完成 **Omarchy（Arch Linux）** 深度适配：支持冷头方向配置、Intel/AMD CPU 温度与 NVIDIA/DRM GPU 监控、休眠自动唤醒，以及基于 Omarchy About Logo 的 **CPU 使用率 / GPU 利用率 / 温度信息高帧率平滑轮播仪表盘**（局部刷新实测约 17.6 FPS），同时也保留对原 Debian 环境、简洁界面与本地官方主题的兼容。

这是社区项目。目前的设备匹配和权限示例针对已验证的 SAMA XW360W（Turing rev C 兼容屏）硬件；不代表所有先马水冷型号或 USB 固件均兼容。

<a id="omarchy-适配说明"></a>
## Omarchy（Arch Linux）适配说明 / Omarchy (Arch Linux) Adaptation

### 已验证水冷与本机环境 / Validated Hardware & Environment

| 项目 | 实机验证信息 |
| --- | --- |
| 适配水冷型号 | **先马 SAMA XW360W**（2.1 英寸 480×480 IPS 圆屏，Turing rev C 协议，HELLO 应答 `chs_5inch.dev1_rom1.88`，ROM=88） |
| 屏幕 USB 接口 | 内置 USB 2.0 Hub 暴露两个 `cdc_acm` 串口：<br>• 显示口：`1d6b:0121`，序列号 `20080411`（`/dev/serial/by-id/usb-Android_Android_20080411-if00`）<br>• 唤醒口：`1a86:ca21`，序列号 `CT21INCH`（`/dev/serial/by-id/usb-Turing_UsbMonitor_CT21INCH-if00`） |
| 操作系统 | **Omarchy（Arch Linux）**，已验证内核 `7.2.15-1-omarchy` / `7.3.8-4-omarchy`，Python 3.14 `.venv` |
| CPU / GPU 传感器 | Intel Core i5-13600KF（`coretemp` `Package id 0` + `/proc/stat`；优先兼容 AMD `k10temp`/`zenpower`）<br>NVIDIA GeForce RTX 4070 Ti SUPER（`nvidia-smi` 实时温度与利用率；无 NVIDIA 时回退 Linux DRM/hwmon sysfs） |
| 屏幕安装方向 | 支持 `landscape` / `portrait` / `reverse-landscape` / `reverse-portrait`（本机冷头实测为 `portrait`） |

### 在 Omarchy 上完成的适配与优化 / Key Changes & Optimizations

1. **系统托盘服务与本地可视化管理控制台**（`src/sama_lcd/tray.py`、`src/sama_lcd/web_server.py`、`tray.sh`）
   - 基于标准 `org.kde.StatusNotifierItem` + `com.canonical.dbusmenu` 实现轻量系统托盘服务（兼容 Omarchy Quickshell / Waybar / KDE / GNOME），图标状态环实时反馈水冷屏运行状态；**左键点击托盘图标即可直接进入管理页面**，右键菜单支持快速切换样式与启停服务。
   - 管理页面提供完整的**刷新频率配置**（传感器采样间隔、局部动画帧率 FPS、轮播时长、过渡动画、扫光开关）、**屏幕硬件参数**（亮度、安装方向、Logo 上传）以及**服务启动与运维配置**（systemd 用户服务启停/重启、登录自启开关、一键安装同步 unit 文件、开机延迟启动、休眠自动唤醒开关、日志级别与实时 `journalctl` 日志查看）。
   - 主显示服务 `sama_lcd.app` 支持 **`config.json` 与 DIY 布局文件热重载**：在管理页面修改样式、亮度或刷新间隔后无需断开串口即可实时生效。
2. **3 种预置默认样式 + 可视化 DIY 自定义编辑器**（`src/sama_lcd/styles.py`、`src/sama_lcd/diy.py`）
   - **预设 1 — 品牌徽标轮播（`logo_carousel`）**：上半区展示 Omarchy Logo 并叠加斜向扫光动画，下半区以 ~18 FPS 局部刷新平滑轮播 `CPU LOAD` → `GPU LOAD` → `TEMPERATURE`。
   - **预设 2 — 双弧仪表驾驶舱（`dual_arc_cockpit`）**：左右对称 CPU / GPU 弧形刻度仪表盘 + 顶部实时时钟日期 + 中央 CPU/GPU 双温度大字读数 + 底部内存与功耗/水泵胶囊条，一屏全览关键状态。
   - **预设 3 — 赛博四象限矩阵（`cyber_hud_grid`）**：战术分段霓虹圆环 + 顶部秒级时钟 + 2×2 暗色玻璃数据卡片（CPU / GPU / 内存 / 功耗频率）+ 底部 CPU/GPU 双曲线实时负载波形图。
   - **自定义 DIY 工作室**：支持 480×480 圆屏所见即所得鼠标拖拽排版、参考线与网格吸附、8 类组件（指标数值 / 静态文字 / 进度条 / 圆弧仪表 / 趋势波形 / 自定义图片 / 卡片与分割线 / 数字或指针时钟）、自定义背景图与 5 种表圈样式、模拟高温高负载预览、JSON 导入导出，以及一键保存并应用到水冷屏。
3. **局部刷新加速至 ~17.6 FPS**（`src/sama_lcd/transport.py`、`src/sama_lcd/app.py`）
   - 首帧同步完整 480×480 画面后，切页过渡（共享轴左移淡出 + 右移缓动淡入）与 Logo 扫光均通过 rev C `UPDATE_BITMAP` 仅刷新局部区域（`312×156` / `216×224`），单帧约 **56 ms（约 17.6 FPS）**，较全屏刷新（约 `342 ms` / 2.9 FPS）提速约 6 倍；静止且读数未变化时跳过串口写入。
3. **休眠自动唤醒与冷启动稳定化**（`src/sama_lcd/discovery.py`、`src/sama_lcd/transport.py`）
   - 移除仅针对原 Debian 机器 LG 显示器的 `ttyACM0` 硬拒绝，保留完整的 by-id + sysfs（VID/PID/序列号/接口 00/`cdc_acm`）校验。
   - 连接后自动发送 `ScreenOn()`（`STOP_VIDEO` + `STOP_MEDIA`）并调用 `SetBrightness()`（默认 `85`，可在 `config.json` 或 `--brightness` 调整）主动点亮背光，避免冷启动或系统休眠恢复后串口正常收图但背光熄灭；当显示口 `1d6b:0121` 处于休眠断连状态时，自动通过 `CT21INCH`（`1a86:ca21`）唤醒口拉起显示板。
   - 增加 `SIGTERM` 优雅退出处理，停止或重启 systemd 服务时干净关闭串口。
4. **字体、采样与运行环境适配**（`src/sama_lcd/metrics.py`、`src/sama_lcd/render.py`、`run.sh`）
   - `MetricsSampler` 按 1 秒间隔缓存 CPU/GPU/温度采样并在启动前预采样，避免高频动画重复调用 `nvidia-smi` 并消除首帧 `CPU=--%` 闪烁；`nvidia-smi` 按字段容错 `[N/A]`。
   - 字体回退链适配 Arch/Omarchy，优先使用 `JetBrainsMonoNerdFont` / `AdwaitaMono` / `NotoSans` / `LiberationSans` / `DejaVuSans`。
   - `run.sh` 自动兼容 `.venv` 与 Debian 离线 `vendor/debian-deps` 目录，并通过 `exec` 直接启动进程。

### Omarchy 快速开始与常驻部署 / Omarchy Quick Start & Systemd Service

```sh
# 1. 创建本地虚拟环境并安装依赖
python3 -m venv .venv
.venv/bin/pip install 'pyserial>=3.5,<4' 'Pillow>=11,<13' 'numpy>=2,<3'

# 2. 复制配置（默认已启用 portrait 方向与 assets/about-logo.png 轮播布局）
cp config.example.json config.json

# （可选）从本机 Omarchy About 重新生成 Logo
.venv/bin/python tools/render_about_logo.py ~/.config/omarchy/branding/about.txt assets/about-logo.png

# 3. 离线检测与预览（不写串口）
./run.sh detect
./run.sh preview --slide all --output preview.png

# 4. 安装精确匹配的 udev 规则（同时放行显示口 1d6b:0121 与唤醒口 1a86:ca21）
sudo cp packaging/70-sama-xw360w-lcd.rules /etc/udev/rules.d/
sudo udevadm control --reload-rules
sudo udevadm trigger --action=add --settle -s tty

# 5. 前台试运行（可按需传 --slide-seconds / --transition-seconds / --no-sheen / --orientation）
./run.sh run

# 6. 启用图形登录常驻用户服务与系统托盘服务（启动前请先 Ctrl+C 停止前台进程）
mkdir -p ~/.config/systemd/user
ln -sf "$PWD/packaging/sama-xw360w-lcd.service" ~/.config/systemd/user/sama-xw360w-lcd.service
ln -sf "$PWD/packaging/sama-xw360w-lcd-tray.service" ~/.config/systemd/user/sama-xw360w-lcd-tray.service
systemctl --user daemon-reload
systemctl --user enable --now sama-xw360w-lcd.service sama-xw360w-lcd-tray.service
```

常用调试命令：

```sh
./tray.sh                                            # 前台启动系统托盘服务（左键打开管理页面）
./run.sh web --open                                  # 直接启动并打开 Web 管理页面 / DIY 编辑器
./run.sh styles                                      # 列出 3 个预置样式及自定义 DIY 布局
./run.sh preview --style dual_arc_cockpit            # 离线预览「双弧仪表驾驶舱」样式
./run.sh preview --style cyber_hud_grid              # 离线预览「赛博四象限矩阵」样式
./run.sh show-image assets/about-logo.png            # 发送静态 480×480 图片
./run.sh animate assets/about-logo.png               # 仅播放 Logo 扫光动画
./run.sh run --no-logo                               # 回退到原简洁画面或官方主题
systemctl --user status sama-xw360w-lcd.service      # 查看常驻服务状态
systemctl --user status sama-xw360w-lcd-tray.service # 查看托盘服务状态
journalctl --user -u sama-xw360w-lcd.service -f      # 实时查看服务日志
```

## English

**A Linux application (Omarchy / Arch Linux & Debian) for the 480×480 circular LCD on SAMA XW360W CPU liquid coolers.**
Built on top of [caoddgao/debian-sama-xw360w-lcd](https://github.com/caoddgao/debian-sama-xw360w-lcd), this fork adds full **Omarchy (Arch Linux)** adaptation for the **SAMA XW360W** (`chs_5inch.dev1_rom1.88`, Turing rev C protocol), validated on Intel Core i5-13600KF (`coretemp`) and NVIDIA GeForce RTX 4070 Ti SUPER (`nvidia-smi`, with Linux DRM/hwmon fallback).

Key additions beyond the Debian baseline:
- **System Tray Service & Web Management Console (`src/sama_lcd/tray.py`, `src/sama_lcd/web_server.py`)**: standard `org.kde.StatusNotifierItem` + `com.canonical.dbusmenu` tray icon (left-click opens the local management UI, right-click switches styles and controls the systemd user service). Manage refresh interval, animation FPS, brightness, orientation, startup delay, wake-on-resume, log level, autostart, and live `journalctl` logs—with live `config.json` hot-reload.
- **3 Distinct Built-in Preset Styles (`src/sama_lcd/styles.py`, `src/sama_lcd/dashboard.py`)**:
  1. `logo_carousel` — Omarchy Logo + diagonal sheen with ~17.6 FPS partial-update rotating `CPU LOAD` / `GPU LOAD` / `TEMPERATURE` panels.
  2. `dual_arc_cockpit` — symmetric left/right CPU & GPU arc gauges with radial ticks, digital clock, dual large temp readouts, and RAM/power capsule.
  3. `cyber_hud_grid` — tactical 4-quadrant neon ring, live clock, 2×2 dark-glass telemetry cards (CPU/GPU/RAM/Power), and dual-line CPU/GPU load sparkline.
- **Visual DIY Custom Studio (`src/sama_lcd/diy.py`, `src/sama_lcd/web_ui/`)**: interactive 480×480 circular drag-and-drop canvas with grid snapping, 8 widget types (metrics, static text, progress bars, arc gauges, sparklines, custom images/logos, cards/shapes, clocks), 5 bezel styles, simulated load sliders, JSON import/export, and one-click apply.
- **Orientation, Auto-Wake & Arch/Omarchy Packaging**: configurable display orientation (`portrait` on the validated cooler) and backlight brightness (`brightness: 85`), automatic wake-up via the companion `CT21INCH` (`1a86:ca21`) MCU when `1d6b:0121` is asleep, `ScreenOn()` + `SetBrightness()` initialization (plus automatic re-wake after system suspend/resume), `SIGTERM` graceful shutdown, Arch/Omarchy font fallbacks (`JetBrainsMonoNerdFont` / `AdwaitaMono` / `NotoSans`), `TAG+="uaccess"` udev rules covering both interfaces, and `systemd --user` services.

Device matching and permission rules target the verified SAMA XW360W hardware (`1d6b:0121` / `20080411` and `1a86:ca21` / `CT21INCH`). Support for every SAMA cooler model or USB firmware has not been established. Vendor theme images and fonts are not distributed.

## 来源与许可证 / Upstream and licenses

- 原 Debian 基础项目 / Original Debian base project: [caoddgao/debian-sama-xw360w-lcd](https://github.com/caoddgao/debian-sama-xw360w-lcd).
- USB rev C 通信代码 / USB rev C transport: [mathoudebine/turing-smart-screen-python](https://github.com/mathoudebine/turing-smart-screen-python), commit `2b33ab4f00a096916dd6a1174441a53a7ec33b03`. [保留文件及修改说明 / Vendored files and changes](vendor/turing_rev_c/README.md).
- 主题离线解析 / Offline theme parsing: [netfleece](https://pypi.org/project/netfleece/), MIT license. [来源与兼容性修改 / Provenance and compatibility changes](vendor/netfleece/README.md).
- 本项目采用 GPL-3.0-or-later / This project uses GPL-3.0-or-later: [LICENSE](LICENSE). Third-party license notices are retained alongside their source.

## 首次克隆 / First checkout

```sh
git clone git@github.com:barryzzz/debian-sama-xw360w-lcd.git
cd debian-sama-xw360w-lcd
cp config.example.json config.json
```

随后按下方“本地运行”准备依赖，再执行 `./run.sh detect` 和 `./run.sh preview`。
个人 `config.json` 不提交；示例配置使用简洁画面，不依赖本机官方主题。
Debian 需要 Python 3、venv 和 DejaVu 字体；GTK 主题选择器另外需要系统
`python3-gi` 与 `gir1.2-gtk-4.0`。依赖包版本见 [依赖记录](docs/DEPENDENCIES.md)。

Prepare the local dependencies described under “Local run” below, then use
`./run.sh detect` and `./run.sh preview`. Copy the example configuration before
running the service. Personal configuration, virtual environments, downloaded
packages, logs, and imported vendor assets are excluded from Git. Debian needs
Python 3, venv, and DejaVu fonts; the optional GTK theme picker also needs system
packages `python3-gi` and `gir1.2-gtk-4.0`.

The files in `packaging/` are examples from the validated machine. Adapt their
project paths and local group name before installing them on another machine.
Device checks, setup evidence, and known limitations are documented below and in
[HARDWARE](docs/HARDWARE.md) and [PROTOCOL](docs/PROTOCOL.md).

## 本机运行记录 / Local status

在 Debian 13.7 上显示 `k10temp/Tctl` 和 `/proc/stat` 的总 CPU 占用率。
只读识别、离线渲染、协议审查、静态画面与前台连续显示已验收。
用户服务已启用并正在运行；不得把 LG 的 `/dev/ttyACM0` 当作目标。

On Debian 13.7 the display shows `k10temp/Tctl` and total CPU usage from `/proc/stat`.
Read-only detection, offline rendering, protocol review, a static frame, and continuous
foreground display have been accepted. The user service is enabled and running. The LG
device at `/dev/ttyACM0` must never be used as the target.

## 选择官方主题 / Choosing an official theme

Windows 已安装的先马程序中找到 21 个 480×480 圆屏内置主题。它们已经
转换到本机 `assets/themes/official/`，可运行 `./choose-theme.sh` 打开
带预览的主题选择器。点击主题会立即切换，并在下次登录沿用。
选择器也可切回原来的简洁画面。运行 `./run.sh themes` 列出主题；
`./run.sh preview --theme theme15` 生成离线预览。

The SAMA software installed on Windows contains 21 built-in 480×480 round-screen themes.
They were converted locally to `assets/themes/official/`; run `./choose-theme.sh` to open
a theme picker with previews. Clicking a theme switches immediately and is kept for the
next login. The picker can also switch back to the simple display. `./run.sh themes`
lists the themes; `./run.sh preview --theme theme15` renders an offline preview.

官方 `.turtheme` 含图片、字体和布局，不是单张背景图。当前实现显示静态
主题及实时 CPU/GPU/内存等 Debian 可读指标；动画暂以静态首帧显示，
不可读的专有传感器不伪造数值。官方素材仅在本机保留，已排除 Git。
导入来源和细节见 [主题说明](assets/themes/README.md)。
主题 15 的 `USAGE` 弧条按官方预览显示完整底轨，并随 CPU 使用率填充。
主题 18 的 CPU 功率读取本机 RAPL CPU 封装能耗，以相邻读数换算平均瓦数；
首次读数会暂时显示 `--`，随后每秒更新。
主题 17 的 `CPU USE` 图形保留最近 64 次 CPU 使用率采样，绘制曲线、填充和边框；
空闲时曲线会贴近图框底部。
主题 04 的 `WATERPUMP` 读取 ASUS EC 的 `CPU_Opt` 转速；与主板约 2510 RPM 的读数核对后，
实机读到约 2510 RPM，离线预览显示为 `2514R`。本机已通过 DKMS 安装新版
`asus-ec-sensors` 并设置开机加载；安装后的再次重启仍待验证，详情见
[硬件记录](docs/HARDWARE.md)。传感器不可读时显示 `--`。

An official `.turtheme` contains images, fonts, and a layout, not a single background
image. The current implementation shows the theme statically with live readings that
Debian can provide, such as CPU, GPU, and memory. Animations are shown as their first
frame, and proprietary sensors that cannot be read are never faked. Official assets stay
on the local machine and are excluded from Git. See the [theme notes](assets/themes/README.md)
for import sources and details.
Theme 15's `USAGE` arc shows the full base track as in the official preview and fills
with CPU usage.
Theme 18's CPU power reads the local RAPL CPU package energy counter and converts
consecutive readings into average watts; the first reading shows `--`, then it updates
every second.
Theme 17's `CPU USE` graph keeps the last 64 CPU usage samples and draws the curve, fill,
and border; when idle the curve stays near the bottom of the frame.
Theme 04's `WATERPUMP` reads the `CPU_Opt` speed from the ASUS EC. Checked against the
motherboard's reading of about 2510 RPM, the live value is about 2510 RPM and the offline
preview shows `2514R`. A newer `asus-ec-sensors` was installed through DKMS and set to
load at boot; a reboot after installation is still to be verified, see
[HARDWARE](docs/HARDWARE.md). Unreadable sensors show `--`.

## 当前验证 / Current safeguards

- 唯一允许的路径：`/dev/serial/by-id/usb-Android_Android_20080411-if00`。
- 程序每次打开前验证链接、`1d6b:0121`、序列号 `20080411`、接口 00、`cdc_acm` 驱动；打开后核对设备号。
- `detect` 为只读；`probe` 只发送一次上游 rev C `HELLO` 并限时读取 23 字节；异常响应立即停止。
- `show-once` 仅在有效 `HELLO` 后发送候选 480×480 的单帧 `TEST`。本机 480×480 画面和方向已目视确认，其他机器仍需验证。
- `run` 每秒更新一次；短暂失联时等待原设备回来并重新核实身份，身份或协议不匹配时退出。
- 精确匹配目标 USB 身份的 udev 规则与图形登录用户服务已安装，状态和回退见下文。
- CPU 封装能耗计数器仅授权本机 `renping` 用户组读取，用于主题 18 的瓦数显示。

- The only allowed path is `/dev/serial/by-id/usb-Android_Android_20080411-if00`.
- Before every open the program checks the link, `1d6b:0121`, serial `20080411`, interface 00, and the `cdc_acm` driver; after opening it checks the device number.
- `detect` is read-only; `probe` sends a single upstream rev C `HELLO` and reads 23 bytes with a timeout; any unexpected response stops it immediately.
- `show-once` sends one candidate 480×480 `TEST` frame only after a valid `HELLO`. The 480×480 image and orientation were visually confirmed on this machine; other machines still need verification.
- `run` updates once per second. After a short disconnect it waits for the same device to return and re-verifies its identity; it exits on an identity or protocol mismatch.
- A udev rule that exactly matches the target USB identity and a graphical-login user service are installed; status and rollback are described below.
- Only the local `renping` group may read the CPU package energy counter, used for the wattage in theme 18.

<a id="本地运行"></a>
## 本地运行 / Local run

`run.sh` 使用项目里的 Python venv 与从 Debian 官方包离线提取的依赖，未执行第三方安装脚本。
源码留在项目内；系统外安装两条精确匹配的 udev 规则及指向项目内 unit 的用户服务链接。

`run.sh` uses the project's Python venv and dependencies extracted offline from official
Debian packages; no third-party install scripts are run. The source stays inside the
project; outside it, only two exactly matching udev rules and a user service link pointing
to the unit in the project are installed.

```sh
./run.sh detect                    # 只读 / read-only
./run.sh preview --output preview.png  # 只写本项目 PNG / writes a PNG in the project only
./run.sh probe                     # 需要临时串口授权；单次 HELLO / needs temporary serial access; single HELLO
./run.sh show-once                 # 仅在 HELLO 匹配后试屏 / test frame only after a matching HELLO
./run.sh run                       # 试屏目视确认后才运行 / run only after the test frame is visually confirmed
./run.sh run --background assets/themes/my-background.png
```

如需在同一 Debian 13.7 机器重新准备项目内依赖：

To prepare the in-project dependencies again on the same Debian 13.7 machine:

```sh
python3 -m venv --without-pip .venv
apt download python3-pil python3-serial python3-numpy libraqm0
mkdir -p vendor/debian-deps
for package in python3-*.deb libraqm0_*.deb; do dpkg-deb -x "$package" vendor/debian-deps; done
```

这些命令只在项目中创建文件，不安装系统包。当前实际包版本与校验值见
[依赖记录](docs/DEPENDENCIES.md)。

These commands only create files inside the project and do not install system packages.
The exact package versions and checksums are in [DEPENDENCIES](docs/DEPENDENCIES.md).

背景接受 PNG/JPEG 等 Pillow 可读文件，缩放到 480×480。默认背景为自绘纯色。
可先用 `./run.sh preview --background assets/themes/文件名.png` 离线预览。
登录服务从项目内的 `config.json` 读取 `background`，可填
`assets/themes/文件名.png`；修改后用
`systemctl --user restart sama-xw360w-lcd.service` 应用。
按 `Ctrl+C` 停止前台程序。若数值不可读，显示 `--`。

Backgrounds can be PNG/JPEG or any other file Pillow can read, scaled to 480×480. The
default background is a plain drawn color. Preview offline first with
`./run.sh preview --background assets/themes/<file>.png`. The login service reads
`background` from the project's `config.json`, e.g. `assets/themes/<file>.png`; apply
changes with `systemctl --user restart sama-xw360w-lcd.service`. Press `Ctrl+C` to stop
the foreground program. Unreadable values show `--`.

当前账户不在 `dialout` 组。验收期间曾对 `/dev/ttyACM1` 使用临时 ACL，
现已撤销。已安装的精确 udev 规则使目标节点为 `root:renping 0660`；
LG 的 `/dev/ttyACM0` 仍是 `root:dialout 0660`。

The current account is not in the `dialout` group. A temporary ACL on `/dev/ttyACM1` was
used during acceptance and has been revoked. The installed exact udev rule makes the target
node `root:renping 0660`; the LG device `/dev/ttyACM0` remains `root:dialout 0660`.

登录自启动状态：

Login autostart status:

```sh
systemctl --user status sama-xw360w-lcd.service
journalctl --user -u sama-xw360w-lcd.service -f
systemctl --user stop sama-xw360w-lcd.service
systemctl --user start sama-xw360w-lcd.service
```

## 回退 / Rollback

1. `systemctl --user disable --now sama-xw360w-lcd.service` 停止并禁用登录自启动。
2. 如果仍有 unit 链接，可用 `unlink ~/.config/systemd/user/sama-xw360w-lcd.service` 删除链接，再运行 `systemctl --user daemon-reload`。
3. `pkexec rm /etc/udev/rules.d/70-sama-xw360w-lcd.rules` 删除权限规则，
   `pkexec udevadm control --reload-rules` 重新加载；对目标节点重新插拔或触发 udev 以恢复默认权限。
   如需撤销 CPU 功率读取权限，同样删除 `/etc/udev/rules.d/71-sama-cpu-power.rules`，
   并将 `/sys/class/powercap/intel-rapl:0/energy_uj` 恢复为 `root:root 0400`。
4. 删除本项目目录中的 `.venv/`、`vendor/debian-deps/`、预览和日志即可移除本地运行依赖；程序不会改水泵、风扇、固件。

1. `systemctl --user disable --now sama-xw360w-lcd.service` stops and disables login autostart.
2. If a unit link remains, remove it with `unlink ~/.config/systemd/user/sama-xw360w-lcd.service`, then run `systemctl --user daemon-reload`.
3. Remove the permission rule with `pkexec rm /etc/udev/rules.d/70-sama-xw360w-lcd.rules` and reload with
   `pkexec udevadm control --reload-rules`; replug the target device or trigger udev to restore default permissions.
   To revoke CPU power access, likewise remove `/etc/udev/rules.d/71-sama-cpu-power.rules`
   and restore `/sys/class/powercap/intel-rapl:0/energy_uj` to `root:root 0400`.
4. Deleting `.venv/`, `vendor/debian-deps/`, previews, and logs from the project directory removes the local runtime dependencies. The program never changes pump, fan, or firmware settings.

2026-10-22 从 Windows 重启到 Debian 的首次实测：用户服务确实自动启动，
但目标屏幕第一次 `HELLO` 返回空应答，服务退出，屏幕未显示。稍后同一
设备身份和权限下手动 `probe` 成功；现对这种空应答每隔 2 秒最多重试
10 次，非空错误应答仍立即退出。修复后手动重启服务已连接并发送画面。
修复后的再次跨系统重启、真正注销/重新登录和 USB 短暂失联仍待实测。

First real test on 2026-10-22, rebooting from Windows into Debian: the user service did
start automatically, but the screen's first `HELLO` returned an empty reply, the service
exited, and nothing was displayed. A manual `probe` shortly afterwards with the same device
identity and permissions succeeded. Empty replies are now retried every 2 seconds, up to 10
times; non-empty error replies still exit immediately. After the fix, a manual service
restart connected and sent a frame. Another cross-OS reboot, a real logout/login, and a
brief USB disconnect after the fix are still to be tested.

离线测试 / Offline tests:

```sh
# Omarchy / Arch Linux (.venv)
PYTHONPATH=src .venv/bin/python -m unittest discover -s tests -v

# Debian (offline vendor/debian-deps)
PYTHONPATH=src:vendor/debian-deps/usr/lib/python3/dist-packages LD_LIBRARY_PATH=vendor/debian-deps/usr/lib/x86_64-linux-gnu .venv/bin/python -m unittest discover -s tests -v
```

后续维护架构、AI 迭代指南与实机记录见 [ARCHITECTURE](docs/ARCHITECTURE.md)、[AGENTS](AGENTS.md)、[HARDWARE](docs/HARDWARE.md)、[PROTOCOL](docs/PROTOCOL.md) 和 [VALIDATION](docs/VALIDATION.md)。
上游传输代码与许可证见 [vendor/turing_rev_c](vendor/turing_rev_c/README.md)。

Further architecture, AI iteration guide, and hardware notes are in [ARCHITECTURE](docs/ARCHITECTURE.md), [AGENTS](AGENTS.md), [HARDWARE](docs/HARDWARE.md), [PROTOCOL](docs/PROTOCOL.md), and [VALIDATION](docs/VALIDATION.md).
The upstream transport code and its license are in [vendor/turing_rev_c](vendor/turing_rev_c/README.md).
