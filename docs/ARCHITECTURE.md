# 架构与维护指南 / Architecture & Maintenance Guide

版本：`0.2.0` · 最后更新：2026-12-26

本文档记录 `sama-xw360w-lcd` 当前的工程目录分工、双 Python 运行时机制、核心数据流、配置与 DIY Schema 规范以及日常维护扩展清单。

---

## 1. 目录与模块职责

```text
debian-sama-xw360w-lcd/
├── AGENTS.md                        # AI 协作与迭代指南（约束、测试、扩展入口）
├── README.md                        # 项目总览、Omarchy/Debian 快速开始与常用命令
├── config.example.json              # 配置模板（实际运行读取未入 Git 的 config.json）
├── run.sh                           # 主入口脚本（使用 .venv/bin/python 运行 sama_lcd.cli）
├── tray.sh                          # 托盘入口脚本（使用系统 /usr/bin/python3 运行 sama_lcd.tray）
├── choose-theme.sh                  # 旧版 GTK4 官方主题选择器入口（保留兼容）
├── pyproject.toml                   # 包元数据、依赖与 CLI 入口定义
├── assets/
│   ├── about-logo.png               # 默认 Omarchy Logo（480×480）
│   └── themes/                      # 本机导入的官方主题目录（素材排除 Git）
├── user_data/                       # 运行期用户数据（已排除 Git）
│   ├── layouts/*.json               # 用户保存的自定义 DIY 布局文件
│   └── uploads/*                    # 管理页面上传的自定义图片/Logo/背景素材
├── docs/
│   ├── ARCHITECTURE.md              # 本文档：当前架构与维护手册
│   ├── HARDWARE.md                  # USB 硬件身份、传感器与端口验证记录
│   ├── PROTOCOL.md                  # Turing rev C 协议细节与帧刷新行为
│   ├── STAGES.md                    # 阶段里程碑与回退说明
│   ├── VALIDATION.md                # 发布检查与离线测试复现
│   ├── DEPENDENCIES.md              # Debian 离线依赖包记录
│   └── DESIGN.md                    # 初始 Debian 设计与施工记录（历史归档）
├── packaging/                       # udev 规则、systemd user units、.desktop 入口
├── tools/                           # 辅助工具（Logo 生成、官方主题导入）
├── vendor/                          # 固定版本第三方源码与许可证（turing_rev_c、netfleece）
├── tests/                           # 离线单元测试与本地 HTTP 接口集成测试
└── src/sama_lcd/
    ├── config.py                    # 配置 Schema、默认值、范围校验、原子读写与文件 mtime
    ├── discovery.py                 # 只读 USB 身份核验（by-id + sysfs VID/PID/serial/iface/driver）
    ├── transport.py                 # 受保护 rev C 串口会话、背光点亮、休眠唤醒与局部刷新
    ├── metrics.py                   # CPU/GPU/RAM/功耗/频率/水泵/磁盘采样器 + 滚动历史队列
    ├── render.py                    # 字体加载链与极简回退渲染
    ├── dashboard.py                 # 预设 1（LogoDashboard，支持 ~18 FPS 局部区域更新）
    ├── styles.py                    # 3 种预置样式注册表、Preset 2/3 渲染器与工厂函数
    ├── diy.py                       # 自定义 DIY JSON Schema、模板、持久化与 8 类组件渲染器
    ├── official.py                  # 本地官方 .turtheme 主题渲染器（兼容保留）
    ├── animation.py                 # 单图扫光动画模式（CLI `animate`）
    ├── app.py                       # 主显示守护循环、休眠恢复、配置/DIY 热重载
    ├── service_ctl.py               # systemd --user 启停/自启/unit 生成、日志与硬件巡检
    ├── web_server.py                # 零依赖本地 ThreadingHTTPServer 管理后台与 REST/PNG API
    ├── web_ui/                      # 管理页面与可视化 DIY 编辑器（纯原生 HTML/CSS/JS）
    │   ├── index.html
    │   ├── styles.css
    │   └── app.js
    ├── tray.py                      # StatusNotifierItem + DBusMenu 系统托盘服务
    ├── theme_picker.py              # 旧版 GTK4 官方主题选择器（兼容保留）
    └── cli.py                       # 统一 CLI 命令入口
```

---

## 2. 双 Python 运行时设计（核心架构约定）

项目在 Arch / Omarchy 与 Debian 上保持零额外构建工具、零外部桌面框架 pip 依赖，采用清晰的**双进程分工**：

1. **主显示服务 & Web 管理后台（`.venv/bin/python` via `run.sh`）**
   - 依赖：`pyserial`、`Pillow`、`numpy`（均在 `.venv` 中）。
   - `sama-lcd run`：独占已核验的水冷 USB 串口，渲染 480×480 图像帧并监听 `config.json` 与当前 DIY 布局文件的 `mtime` 实现热重载。
   - `sama-lcd web`：监听 `127.0.0.1:18360`（可配置），直接复用与实体屏完全一致的 Pillow 渲染引擎生成预览 PNG，提供配置读写、DIY 布局管理、图片上传与 `systemctl --user` 控制 API。
2. **系统托盘服务（`/usr/bin/python3` via `tray.sh`）**
   - 依赖：仅系统自带的 PyGObject (`gi.repository.GLib` / `Gio`) 与 Python 标准库。
   - **重要约束**：`tray.py` 不可在顶层导入 `PIL`、`numpy` 或 `serial`（系统 Python 默认不含 `.venv` 包）；托盘图标通过纯 Python 生成抗锯齿 ARGB32 像素数据（`IconPixmap`），并通过本地 HTTP `/api/health` 与管理后台同步状态、样式和传感器温控。
   - 启动时自动检测管理后台是否在线；若未启动则以子进程方式拉起 `./run.sh web`，退出时自动回收子进程。

---

## 3. 配置与热重载机制

配置文件：`config.json`（由 [`src/sama_lcd/config.py`](../src/sama_lcd/config.py) 统一校验，通过同目录临时文件 + `os.replace` 原子写入）。

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `style` | `"logo_carousel"` | `logo_carousel` / `dual_arc_cockpit` / `cyber_hud_grid` / `custom` / `official` / `simple` |
| `custom_layout` | `null` | `style == "custom"` 时对应的 DIY 布局 ID（读取 `user_data/layouts/<id>.json`） |
| `orientation` | `"portrait"` | `portrait` / `landscape` / `reverse-portrait` / `reverse-landscape` |
| `brightness` | `85` | 背光亮度 `0–100` |
| `sample_interval` | `1.0` | 传感器采样间隔（秒，`0.25–10.0`） |
| `fps` | `18.0` | 局部动画帧率（`1.0–24.0`） |
| `slide_seconds` | `4.0` | 轮播每页停留时长（秒） |
| `transition_seconds` | `0.45` | 轮播切页动画时长（秒） |
| `sheen` / `sweep` | `true` / `1.0` | Logo 扫光动画开关与扫光时长（秒） |
| `wake_on_resume` | `true` | 系统休眠恢复后自动发送 `ScreenOn` + `SetBrightness` |
| `startup_delay` | `0.0` | 服务启动等待延迟（秒，`0–60`） |
| `log_level` | `"INFO"` | `DEBUG` / `INFO` / `WARNING` / `ERROR` |
| `manager_host` / `manager_port` | `"127.0.0.1"` / `18360` | 本地 Web 管理后台地址与端口 |

**热重载流程**：`app.py` 内的 `_ConfigWatcher` 每隔 `0.35s` 检查 `config.json` 及当前激活 DIY 布局文件的 `mtime`；若检测到变更则抛出内部 `_ConfigReload` 信号，在不关闭串口的前提下平滑切换渲染器、亮度、方向与采样频率。

---

## 4. REST API 速查（`web_server.py`）

- `GET /api/health`：托盘/前端轮询健康状态、当前样式、水冷服务状态与最新指标。
- `GET /api/state`：管理页面首屏完整状态（配置、3 个预设、DIY 列表、数据源、素材、服务状态、USB 硬件状态、指标历史）。
- `POST /api/config`：原子更新配置（传 `"restart_service": true` 可同时重启 `sama-xw360w-lcd.service`）。
- `GET /api/preview/current.png`、`GET /api/preview/preset/<style_id>.png`：实时/模拟渲染 480×480 PNG 预览。
- `GET/POST /api/layouts`、`GET/DELETE /api/layouts/<id>`：DIY 布局列表、读取、保存（支持 `apply: true` 一键切换）与删除。
- `POST /api/preview/custom`：提交未保存的 DIY JSON 与可选模拟指标，实时返回 480×480 PNG 预览。
- `GET /api/template/<template_id>`：返回可编辑 DIY 初始模板（`starter` / `dual_arc_cockpit` / `cyber_hud_grid` / `blank`）。
- `GET /api/assets`、`POST /api/assets/upload`：列出/上传自定义图片素材（限 8 MB，Pillow 校验，保存在 `user_data/uploads/`）。
- `POST /api/service/install`、`POST /api/service/<unit>/<action>`、`GET /api/logs`：systemd 用户服务安装、启停自启与日志拉取。

---

## 5. 日常维护与扩展清单

### 新增第 N 个预置样式
1. 在 `src/sama_lcd/styles.py` 实现渲染类（提供 `render(metrics, history=..., now=...) -> Image.Image` 和 `frame_key(metrics, now=...) -> tuple`）。
2. 在 `PRESETS` 列表注册元数据，并在 `build_style_renderer()` 中添加分支。
3. 将新 `style_id` 加入 `src/sama_lcd/config.py` 的 `VALID_STYLES` 和 `src/sama_lcd/app.py` 的 `_run_full_frame_style` 分支。
4. （可选）在 `src/sama_lcd/diy.py` 的 `make_template_layout()` 中增加对应的可编辑 DIY 克隆模板，并在 `src/sama_lcd/tray.py` 菜单中暴露快捷入口。
5. 补充 `tests/test_iteration.py` 单元测试，并用 `./run.sh preview --style <id>` 离线出图目视验收 480×480 圆屏安全区（半径 `≤ 212px`）。

### 新增 DIY 组件类型或传感器数据源
1. **新增数据源**：在 `src/sama_lcd/metrics.py` 扩展 `SystemMetrics` 字段（带 `None` 默认值）与 `MetricsSampler.sample()` -> 在 `src/sama_lcd/diy.py` 的 `METRIC_SOURCES` 与 `resolve_metric_value()` 注册（前端下拉菜单会自动拉取 `METRIC_SOURCES`）。
2. **新增 DIY 组件**：在 `src/sama_lcd/diy.py` 的 `normalize_layout()` 与 `CustomLayoutRenderer.render()` 实现渲染 -> 在 `web_ui/index.html` 工具栏与 `web_ui/app.js` 的 `ELEMENT_DEFAULTS`、`renderElementInspector()`、`handleSize()` 中添加编辑控件。

### 故障排查常用命令
```sh
# 离线检测设备与传感器
./run.sh detect

# 运行全量离线测试 + 前端语法检查
PYTHONPATH=src .venv/bin/python -m unittest discover -s tests -v
node --check src/sama_lcd/web_ui/app.js

# 查看两个用户服务状态与实时日志
systemctl --user status sama-xw360w-lcd.service sama-xw360w-lcd-tray.service
journalctl --user -u sama-xw360w-lcd.service -n 80 --no-pager
journalctl --user -u sama-xw360w-lcd-tray.service -n 80 --no-pager
```
