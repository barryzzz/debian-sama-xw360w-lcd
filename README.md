# SAMA XW360W LCD — 先马水冷圆屏 Linux 驱动、托盘与 DIY 管理控制台

[显示效果图](#显示效果图一览) · [管理页面与 DIY 截图](#管理控制台与-diy-编辑器预览) · [配置功能详解](#配置功能详解) · [快速安装与部署](#快速安装与部署) · [常用命令](#常用-cli-命令) · [English Summary](#english-summary)

**面向 Linux（主维护于 Omarchy / Arch Linux，兼容 Debian）的先马 SAMA XW360W 2.1 英寸 480×480 圆形水冷屏应用。**
提供受 USB 身份保护的 Turing rev C 串口守护服务、标准 Linux 系统托盘（左键直达管理页）、零额外依赖本地 Web 管理控制台、**3 套预置默认样式**、**480×480 可视化 DIY 编辑器**，以及修改后即时生效的 **配置热重载** 能力。

> **安全边界**：本程序仅与经 `by-id` + `sysfs`（VID/PID/序列号/接口 `00`/`cdc_acm`）严格核验的 SAMA XW360W 显示口（`1d6b:0121`）与休眠唤醒口（`1a86:ca21`）通信，不触碰其他串口，不修改水泵、风扇或固件设置。

---

## 显示效果图一览

内置 **3 套不同布局风格的预置样式**，外加完全自由组合的 **DIY 自定义模式**（以下均为本程序渲染器离线输出的 480×480 实机圆屏画面）：

| 预设 1：品牌徽标轮播 (`logo_carousel`) | 预设 2：双弧仪表驾驶舱 (`dual_arc_cockpit`) | 预设 3：赛博四象限矩阵 (`cyber_hud_grid`) | 自定义 DIY 示例 (`custom`) |
| :---: | :---: | :---: | :---: |
| <img src="docs/images/preset-logo-carousel.png" width="200" alt="品牌徽标轮播" /> | <img src="docs/images/preset-dual-arc-cockpit.png" width="200" alt="双弧仪表驾驶舱" /> | <img src="docs/images/preset-cyber-hud-grid.png" width="200" alt="赛博四象限矩阵" /> | <img src="docs/images/diy-custom-preview.png" width="200" alt="自定义 DIY 效果" /> |
| 上半区居中 Logo + 斜向柔光扫光，下半区以 **~17.6 FPS 局部刷新** 平滑轮播 CPU / GPU / 温度 | 左右对称 CPU / GPU 弧形刻度表 + 顶部实时时钟日期 + 中央双温度核心读数 + 底部内存与功耗条 | 四段式霓虹战术外环 + 秒级时钟 + 2×2 暗色玻璃指标卡片 + 底部双曲线实时负载波形图 | 自由组合图片/Logo、数值、进度条、圆弧、波形、时钟与 5 种圆屏表圈，所见即所得 |

---

## 管理控制台与 DIY 编辑器预览

启动系统托盘服务后，状态栏会显示实时圆环托盘图标（绿=运行中 / 琥珀=未启动 / 红=异常）：
- **左键点击托盘图标**：直接打开本地管理控制台（优先以 Chromium `--app` 独立窗口打开，否则使用默认浏览器）
- **右键托盘菜单**：一键切换 3 套预设或自定义 DIY、启动/重启/停止水冷屏服务、切换登录自启

### 1. 预设样式总览与实时圆屏预览
左侧实时同步当前水冷屏画面与本机传感读数，右侧一键切换 3 套预置样式或基于任意预设克隆进入 DIY 编辑：

![预设样式与实时预览](docs/images/web-manager-presets.png)

### 2. 可视化 DIY 工作室
480×480 圆屏画布直接由服务端 Pillow 引擎实时渲染（与实体水冷屏像素完全一致），支持鼠标拖拽定位、中心参考线与 4px 网格吸附、方向键像素微调、模拟高温高负载测试滑块、上传自定义背景/Logo 及 JSON 导入导出：

![DIY 可视化编辑器](docs/images/web-manager-diy.png)

### 3. 刷新频率与屏幕硬件配置
统一管理传感器采样间隔、动画刷新帧率（FPS）、轮播停留/过渡时长、扫光动画、背光亮度、4 向屏幕安装方向与默认 Logo，保存即可热生效：

![刷新频率与显示配置](docs/images/web-manager-display.png)

### 4. systemd 服务控制、启动配置与日志监控
图形化启停/重启水冷屏主服务与托盘服务、切换登录开机自启、一键安装同步 unit 文件、配置开机启动延迟与休眠自动唤醒，并内嵌实时 USB 硬件核验与 `journalctl --user` 日志视图：

![服务与启动配置](docs/images/web-manager-service.png)

---

## 配置功能详解

项目运行配置保存在仓库根目录的 `config.json`（个人配置已排除 Git，模板见 [`config.example.json`](config.example.json)）。
既可以在 **Web 管理页面** 中图形化修改，也可以手动编辑 `config.json`——主显示服务 `sama-xw360w-lcd.service` 会每隔 `0.35s` 自动监听 `config.json` 与当前 DIY 布局文件的变更并**热重载生效**，无需断开串口。

### 1. 样式与屏幕硬件配置

| 配置项 | 默认值 | 可选值 / 范围 | 支持热重载 | 说明 |
| --- | --- | --- | :---: | --- |
| `style` | `"logo_carousel"` | `logo_carousel` / `dual_arc_cockpit` / `cyber_hud_grid` / `custom` / `official` / `simple` | ✅ | 当前激活的显示样式模式 |
| `custom_layout` | `null` | `user_data/layouts/` 中的布局 ID | ✅ | `style` 为 `custom` 时加载的自定义 DIY 布局 |
| `brightness` | `85` | `0` ~ `100` | ✅ | 屏幕背光亮度百分比，变更后自动下发 `SetBrightness()` |
| `orientation` | `"portrait"` | `portrait` / `landscape` / `reverse-portrait` / `reverse-landscape` | ✅ | 屏幕物理安装方向（本机 SAMA XW360W 实测为 `portrait`） |
| `logo` | `"assets/about-logo.png"` | 相对仓库路径或绝对路径 | ✅ | `logo_carousel` 样式使用的顶部 Logo 图片（支持页面上传） |
| `background` | `null` | 图片路径或 `null` | ✅ | `simple` 极简回退模式的可选背景图 |
| `theme` | `null` | 本地官方主题 ID 或 `null` | ✅ | `official` 模式下使用的已导入官方 `.turtheme` ID |

### 2. 刷新频率与动画参数配置

| 配置项 | 默认值 | 可选值 / 范围 | 支持热重载 | 说明 |
| --- | --- | --- | :---: | --- |
| `sample_interval` | `1.0` | `0.25` ~ `10.0`（秒） | ✅ | CPU/GPU/温度/内存/功耗采样与画面数据刷新间隔；越小越实时 |
| `fps` | `18.0` | `1.0` ~ `24.0` | ✅ | 局部刷新动画目标帧率（轮播切页过渡与扫光），硬件推荐 `12 ~ 18` |
| `slide_seconds` | `4.0` | `1.0` ~ `60.0`（秒） | ✅ | `logo_carousel` 模式下每页轮播停留时长 |
| `transition_seconds` | `0.45` | `0.0` ~ `2.0`（秒） | ✅ | `logo_carousel` 切页共享轴滑动淡入淡出时长；设为 `0` 直接切换 |
| `sheen` | `true` | `true` / `false` | ✅ | 是否开启 `logo_carousel` 的 Logo 斜向柔光扫光动画 |
| `sweep` | `1.0` | `0.0` ~ `5.0`（秒） | ✅ | 单次 Logo 扫光动画持续时长 |

### 3. 服务启动与运维配置

| 配置项 | 默认值 | 可选值 / 范围 | 支持热重载 | 说明 |
| --- | --- | --- | :---: | --- |
| `wake_on_resume` | `true` | `true` / `false` | ✅ | 检测到系统从挂起/休眠恢复时，自动重新执行 `ScreenOn()` + `SetBrightness()` 点亮背光 |
| `startup_delay` | `0.0` | `0.0` ~ `60.0`（秒） | 重启生效 | 主显示服务启动时的等待缓冲时间（开机 USB 枚举较慢时建议设 `2 ~ 5` 秒） |
| `log_level` | `"INFO"` | `DEBUG` / `INFO` / `WARNING` / `ERROR` | ✅ | 服务运行日志级别（在管理页面日志面板或 `journalctl --user` 中查看） |
| `manager_host` | `"127.0.0.1"` | IP 地址 | 重启托盘 | 本地管理后台监听地址，默认仅限本机访问确保安全 |
| `manager_port` | `18360` | `1024` ~ `65535` | 重启托盘 | 本地 Web 管理页面与 REST API 监听端口 |
| `auto_apply` | `true` | `true` / `false` | ✅ | 管理页面切换样式或保存 DIY 后是否即时生效 |

<details>
<summary>展开查看完整 <code>config.example.json</code> 示例</summary>

```json
{
  "style": "logo_carousel",
  "custom_layout": null,
  "logo": "assets/about-logo.png",
  "background": null,
  "theme": null,
  "orientation": "portrait",
  "brightness": 85,
  "sample_interval": 1.0,
  "slide_seconds": 4.0,
  "transition_seconds": 0.45,
  "sheen": true,
  "fps": 18.0,
  "sweep": 1.0,
  "wake_on_resume": true,
  "startup_delay": 0.0,
  "log_level": "INFO",
  "manager_host": "127.0.0.1",
  "manager_port": 18360,
  "auto_apply": true
}
```

</details>

### 4. DIY 自定义编辑能力清单

DIY 布局以声明式 JSON 保存在 `user_data/layouts/<id>.json`，上传图片素材保存在 `user_data/uploads/`（均已排除 Git）：

- **画布与表圈**：自定义背景底色、上传背景图片与透明度、内容圆形安全区裁切、5 种圆屏表圈（`无边框` / `简约单环` / `双层表圈` / `仪表刻度环` / `霓虹发光环`）及自定义表圈颜色与宽度。
- **8 类可视化组件**：
  1. `metric`（指标数值，支持前缀、单位独立字号、高温/高负载自动变色）
  2. `text`（静态文字，支持圆角胶囊标签背景）
  3. `bar`（圆角进度条，支持动态阈值变色）
  4. `arc`（可调半径/起止角/扫过角的圆弧仪表盘）
  5. `sparkline`（实时滚动历史趋势波形图）
  6. `image`（自定义 Logo / 贴纸上传，支持保持宽高比与圆形头像裁切）
  7. `shape`（圆角玻璃卡片、分割线、装饰圆）
  8. `clock`（数字时钟或模拟指针表盘，可选秒针）
- **18 种内置实时数据源**：`cpu_load`、`cpu_temp`、`gpu_load`、`gpu_temp`、`ram_percent`、`ram_used_gb`、`cpu_power_w`、`gpu_power_w`、`gpu_clock_mhz`、`gpu_mem_percent`、`cpu_clock_mhz`、`pump_rpm`、`disk_percent`、`time_hm`、`time_hms`、`date_md`、`date_ymd`、`weekday`。

---

## 快速安装与部署

### 环境要求

- **Python 3.11+**（运行环境：`.venv` 内仅需 `pyserial`、`Pillow`、`numpy` 三个依赖，Web 管理后台与 DIY 编辑器零新增第三方依赖）
- **系统托盘依赖**：系统 Python 3 附带 PyGObject（Arch/Omarchy：`python-gobject`，Debian：`python3-gi`），支持任意 `StatusNotifierItem` 桌面状态栏（Quickshell / Waybar / KDE Plasma / GNOME AppIndicator）

### 安装步骤（Omarchy / Arch Linux & Debian 通用）

```sh
# 1. 克隆仓库并准备本地虚拟环境
git clone git@github.com:barryzzz/debian-sama-xw360w-lcd.git
cd debian-sama-xw360w-lcd
python3 -m venv .venv
.venv/bin/pip install 'pyserial>=3.5,<4' 'Pillow>=11,<13' 'numpy>=2,<3'

# 2. 初始化个人配置文件
cp config.example.json config.json

# 3. 离线检测 USB 设备与传感器（只读，不写串口）
./run.sh detect

# 4. 安装精确匹配的 udev 规则（同时放行显示口 1d6b:0121 与唤醒口 1a86:ca21）
sudo cp packaging/70-sama-xw360w-lcd.rules /etc/udev/rules.d/
sudo udevadm control --reload-rules
sudo udevadm trigger --action=add --settle -s tty

# 5. 安装并启用水冷屏主服务 + 系统托盘服务（登录后自动启动）
mkdir -p ~/.config/systemd/user ~/.local/share/applications
ln -sf "$PWD/packaging/sama-xw360w-lcd.service" ~/.config/systemd/user/sama-xw360w-lcd.service
ln -sf "$PWD/packaging/sama-xw360w-lcd-tray.service" ~/.config/systemd/user/sama-xw360w-lcd-tray.service
ln -sf "$PWD/packaging/sama-xw360w-lcd-manager.desktop" ~/.local/share/applications/sama-xw360w-lcd-manager.desktop
systemctl --user daemon-reload
systemctl --user enable --now sama-xw360w-lcd.service sama-xw360w-lcd-tray.service
```

> 也可以先执行 `./run.sh web --open` 打开管理页面，在 **「服务与启动」** 标签页中点击 **「安装/同步服务文件」** 自动按当前仓库路径写入 systemd 用户服务。

### 停止与完整回退

```sh
systemctl --user disable --now sama-xw360w-lcd.service sama-xw360w-lcd-tray.service
rm -f ~/.config/systemd/user/sama-xw360w-lcd.service \
      ~/.config/systemd/user/sama-xw360w-lcd-tray.service \
      ~/.local/share/applications/sama-xw360w-lcd-manager.desktop
systemctl --user daemon-reload
```

更多部署细节与 Debian 离线包回退步骤见 [`packaging/README.md`](packaging/README.md) 与 [`docs/DEPENDENCIES.md`](docs/DEPENDENCIES.md)。

---

## 常用 CLI 命令

```sh
# 托盘与管理页面
./tray.sh                                            # 前台启动系统托盘服务（左键打开管理页）
./run.sh web --open                                  # 直接启动并打开本地 Web 管理后台 (127.0.0.1:18360)

# 样式查看与离线视觉预览（不写串口）
./run.sh styles                                      # 列出 3 套预置样式及已保存的自定义 DIY 布局
./run.sh preview --style logo_carousel --slide all   # 离线预览「品牌徽标轮播」全部 3 页
./run.sh preview --style dual_arc_cockpit            # 离线预览「双弧仪表驾驶舱」
./run.sh preview --style cyber_hud_grid              # 离线预览「赛博四象限矩阵」
./run.sh preview --style custom                      # 离线预览当前 DIY 布局

# 硬件检测与前台运行
./run.sh detect                                      # 只读核验 USB 设备、权限与 CPU/GPU/内存读数
./run.sh probe                                       # 发送单次 rev C HELLO 探测
./run.sh run                                         # 前台运行实时显示守护循环（支持热重载）
./run.sh show-image assets/about-logo.png            # 发送单张 480×480 图片

# 服务状态、日志与离线测试
systemctl --user status sama-xw360w-lcd.service sama-xw360w-lcd-tray.service
journalctl --user -u sama-xw360w-lcd.service -f
PYTHONPATH=src .venv/bin/python -m unittest discover -s tests -v
```

---

## 已验证硬件与系统环境

| 项目 | 实机验证信息 |
| --- | --- |
| 适配水冷型号 | **先马 SAMA XW360W**（2.1 英寸 480×480 IPS 圆屏，Turing rev C 协议，HELLO 应答 `chs_5inch.dev1_rom1.88`，ROM=88） |
| USB 串口接口 | • 显示口：`1d6b:0121`，序列号 `20080411`（`/dev/serial/by-id/usb-Android_Android_20080411-if00`）<br>• 唤醒口：`1a86:ca21`，序列号 `CT21INCH`（`/dev/serial/by-id/usb-Turing_UsbMonitor_CT21INCH-if00`） |
| 操作系统 | **Omarchy（Arch Linux / Hyprland / Quickshell）**、**Debian 13**（兼容） |
| 传感器支持 | CPU 温度（AMD `k10temp`/`zenpower`、Intel `coretemp`）+ `/proc/stat` + `/proc/meminfo` + RAPL 封装功耗；GPU（NVIDIA `nvidia-smi` + Linux DRM/hwmon 回退）；可选 ASUS EC 水泵转速 |

---

## 文档索引、来源与许可证

- **项目维护与协作文档**：
  - [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) — 模块架构、双 Python 运行时约束、REST API 与扩展清单
  - [`AGENTS.md`](AGENTS.md) — AI Coding Agent 迭代指南（安全红线、测试校验命令、Backlog）
  - [`docs/HARDWARE.md`](docs/HARDWARE.md) / [`docs/PROTOCOL.md`](docs/PROTOCOL.md) — USB 设备证据与 rev C 协议说明
  - [`docs/STAGES.md`](docs/STAGES.md) / [`docs/VALIDATION.md`](docs/VALIDATION.md) — 阶段验收记录与测试基线
  - [`packaging/README.md`](packaging/README.md) — udev 规则与 systemd 服务部署说明
- **上游来源与许可证**：
  - 原 Debian 基础项目：[caoddgao/debian-sama-xw360w-lcd](https://github.com/caoddgao/debian-sama-xw360w-lcd)
  - USB rev C 传输实现：[mathoudebine/turing-smart-screen-python](https://github.com/mathoudebine/turing-smart-screen-python)（[`vendor/turing_rev_c/README.md`](vendor/turing_rev_c/README.md)）
  - 官方主题离线解析：[netfleece](https://pypi.org/project/netfleece/)（MIT，[`vendor/netfleece/README.md`](vendor/netfleece/README.md)）
  - 本项目采用 **GPL-3.0-or-later** 许可：[`LICENSE`](LICENSE)

---

## English Summary

**Linux driver, system tray, web management console, and visual DIY studio for the 480×480 circular LCD on SAMA XW360W CPU liquid coolers (Omarchy / Arch Linux & Debian).**

- **System Tray Service (`./tray.sh`)**: Standard `org.kde.StatusNotifierItem` + `com.canonical.dbusmenu` tray icon compatible with Quickshell, Waybar, KDE, and GNOME. Left-click opens the local management console (`http://127.0.0.1:18360`); right-click switches styles and controls the systemd user service.
- **Web Management Console & Live Hot-Reload**: Configure sensor polling interval (`sample_interval`), partial-update animation `fps`, slide timing, `brightness`, 4-way `orientation`, `startup_delay`, `wake_on_resume`, `log_level`, systemd unit lifecycle/autostart, and view live `journalctl` logs. Changes hot-reload into the running LCD daemon without disconnecting USB.
- **3 Built-in Preset Styles**: `logo_carousel` (~17.6 FPS partial updates with diagonal sheen), `dual_arc_cockpit` (symmetric CPU/GPU arc gauges, clock, dual temps, RAM/power capsule), and `cyber_hud_grid` (tactical segmented ring, 2×2 telemetry cards, dual-line load sparkline).
- **Visual DIY Studio**: Drag-and-drop 480×480 circular canvas with server-rendered pixel-accurate preview, 8 widget types, 18 live metric sources, custom image uploads, 5 bezel styles, simulated load testing, and JSON import/export.
- **Guarded Hardware Access**: Strictly validates USB `by-id` + `sysfs` (`1d6b:0121` / `20080411` display SoC and `1a86:ca21` / `CT21INCH` wake MCU), initializes backlight via `ScreenOn()` + `SetBrightness()`, and never touches pumps, fans, or firmware endpoints.
