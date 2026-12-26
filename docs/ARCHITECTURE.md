# 架构与维护指南 / Architecture & Maintenance Guide

版本：`0.3.0` · 最后更新：2026-12-26

本文档记录 `sama-xw360w-lcd` 当前的纯 Go 核心架构、目录分工、配置与 DIY Schema 规范、REST API 速查以及日常维护扩展清单。

---

## 1. 目录与模块职责

```text
debian-sama-xw360w-lcd/
├── AGENTS.md                        # AI 协作与迭代指南（约束、测试、扩展入口）
├── README.md                        # 项目总览、效果图、配置说明与快速部署
├── Makefile                         # build / test / verify / clean
├── go.mod / go.sum                  # 纯 Go 依赖（x/image、x/sys、godbus）
├── config.example.json              # 配置模板（实际运行读取未入 Git 的 config.json）
├── run.sh                           # 主入口脚本（运行/按需编译 bin/sama-lcd）
├── tray.sh                          # 托盘入口脚本（等价于 ./run.sh tray）
├── assets/
│   └── about-logo.png               # 默认 Omarchy Logo（480×480）
├── user_data/                       # 运行期用户数据（已排除 Git）
│   ├── layouts/*.json               # 用户保存的自定义 DIY 布局文件
│   └── uploads/*                    # 管理页面上传的自定义图片/Logo/背景素材
├── web_ui/                          # 管理页面与可视化 DIY 编辑器（纯原生 HTML/CSS/JS）
│   ├── index.html
│   ├── styles.css
│   └── app.js
├── cmd/sama-lcd/
│   └── main.go                      # 统一 CLI（detect/styles/preview/probe/show-once/show-image/run/web/tray）
├── internal/
│   ├── config/                      # config.json Schema、范围校验、原子写入与 mtime 监听
│   ├── discovery/                   # 只读 USB 身份核验（by-id + sysfs VID/PID/serial/iface/cdc_acm）
│   ├── transport/                   # 纯 Go Linux termios (115200 8N1 CRTSCTS) + Turing rev C 零分配帧发送
│   ├── metrics/                     # Linux /proc /sys/class/hwmon RAPL DRM nvidia-smi 采样器 + 历史队列
│   ├── render/                      # TrueType 字体 + SDF 抗锯齿矢量 + 3 套预置样式 + DIY 8 组件渲染器
│   ├── service/                     # systemctl --user 启停/自启/unit 同步 + journalctl 日志 + 硬件巡检
│   ├── daemon/                      # 主显示守护循环、休眠恢复重亮、config.json / DIY 实时热重载
│   ├── tray/                        # 纯 Go godbus StatusNotifierItem + DBusMenu 系统托盘（按需拉起 web）
│   └── web/                         # 本地 HTTP 管理后台（托管 web_ui/，页面关闭 3s / 空闲 30s 自动退出）
├── packaging/                       # udev 规则、systemd user units、.desktop 入口
└── docs/                            # 架构、硬件、协议、阶段、验证文档与展示图
```

---

## 2. 运行时架构与内存设计

项目采用**单文件 Go 二进制 + 原生静态 Web 前端**，零 Python、零 CGO、零前端构建工具：

1. **主显示服务（`bin/sama-lcd run` / `sama-xw360w-lcd.service`）**
   - 独占已核验的水冷 USB 串口，`GOMAXPROCS(1)`、`GOGC=10`、`GOMEMLIMIT=5MiB`。
   - 串口编码（`EncodeFullFrameInto` / `EncodeUpdateRegionInto`）与预设画布（`work` 缓冲）均在稳态零分配，独占堆内存 ~6.0 MB（cgroup ~7.5 MB）。
2. **系统托盘服务（`bin/sama-lcd tray` / `sama-xw360w-lcd-tray.service`）**
   - 基于 `github.com/godbus/dbus/v5` 直接实现 `org.kde.StatusNotifierItem` + `com.canonical.dbusmenu`，独占堆内存 ~2.9 MB（cgroup ~3.5 MB），并与 `run` 共享只读代码页。
   - 监听 `NameOwnerChanged` 以在 Quickshell / Waybar 重启后自动重新注册托盘图标。
3. **按需 Web 管理后台（`bin/sama-lcd web --idle-timeout 30`）**
   - 平时不常驻（**0 MB**）。左键点击托盘时 ~40ms 按需启动并打开 Chromium `--app` 窗口；关闭页面（`Super+W`）时 `web_ui/app.js` 发送 `POST /api/ui-closed` 信标，3 秒宽限期无新请求即优雅退出（极端强杀则由 30 秒空闲超时兜底退出）。

---

## 3. 配置与热重载机制

配置文件：`config.json`（由 [`internal/config/config.go`](../internal/config/config.go) 统一校验，通过同目录临时文件 + `os.Rename` 原子写入）。

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `style` | `"logo_carousel"` | `logo_carousel` / `dual_arc_cockpit` / `cyber_hud_grid` / `custom` / `simple` |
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

**热重载流程**：`internal/daemon/daemon.go` 内的 `configWatcher` 每隔 `0.35s` 检查 `config.json` 及当前激活 DIY 布局文件的 `mtime`；若检测到变更则触发内部 `errConfigReload`，在不关闭串口的前提下平滑切换渲染器、亮度、方向与采样频率。

---

## 4. REST API 速查（`internal/web/server.go`）

- `GET /api/health`：前端心跳轮询健康状态、当前样式、水冷服务状态与最新指标。
- `POST /api/ui-closed`：页面 `pagehide`/`beforeunload` 关闭信标，触发 3 秒宽限后自动退出。
- `GET /api/state`：管理页面首屏完整状态（配置、3 个预设、DIY 列表、数据源、素材、服务状态、USB 硬件状态、指标历史）。
- `POST /api/config`：原子更新配置（传 `"restart_service": true` 可同时重启 `sama-xw360w-lcd.service`）。
- `GET /api/preview/current.png`、`GET /api/preview/preset/<style_id>.png`：实时/模拟渲染 480×480 PNG 预览。
- `GET/POST /api/layouts`、`GET/DELETE /api/layouts/<id>`：DIY 布局列表、读取、保存（支持 `apply: true` 一键切换）与删除。
- `POST /api/preview/custom`：提交未保存的 DIY JSON 与可选模拟指标，实时返回 480×480 PNG 预览。
- `GET /api/template/<template_id>`：返回可编辑 DIY 初始模板（`starter` / `dual_arc_cockpit` / `cyber_hud_grid` / `blank`）。
- `GET /api/assets`、`POST /api/assets/upload`：列出/上传自定义图片素材（限 8 MB，图像解码校验，保存在 `user_data/uploads/`）。
- `POST /api/service/install`、`POST /api/service/<unit>/<action>`、`GET /api/logs`：systemd 用户服务安装、启停自启与日志拉取。

---

## 5. 日常维护与扩展清单

### 新增预置样式
1. 在 `internal/render/presets.go` 实现渲染结构（满足 `FullFrameRenderer` 接口：`Render(m, history, now)` 与 `FrameKey(m, now)`，复用内部 `work` 画布）。
2. 在 `Presets` 切片注册元数据，并将 `style_id` 加入 `internal/config/config.go` 的 `ValidStyles`、`internal/daemon/daemon.go`、`internal/web/server.go` 与 `cmd/sama-lcd/main.go`。
3. （可选）在 `internal/render/diy.go` 的 `MakeTemplateLayout()` 添加可编辑 DIY 克隆模板，并在 `internal/tray/tray.go` 菜单暴露快捷入口。
4. 补充 `internal/render/render_test.go` 测试，并用 `./run.sh preview --style <id>` 离线出图目视验收 480×480 圆屏安全区（半径 `≤ 212px`）。

### 新增 DIY 组件类型或传感器数据源
1. **新增数据源**：在 `internal/metrics/metrics.go` 扩展 `SystemMetrics` 字段与 `Sampler.Sample()` -> 在 `internal/render/diy.go` 的 `MetricSources` 与 `ResolveMetricValue()` 注册（前端下拉菜单会自动拉取）。
2. **新增 DIY 组件**：在 `internal/render/diy.go` 的 `NormalizeLayout()` 与 `CustomLayoutRenderer.Render()` 实现渲染 -> 在 `web_ui/index.html` 工具栏与 `web_ui/app.js` 的 `ELEMENT_DEFAULTS`、`renderElementInspector()`、`handleSize()` 中添加编辑控件。

### 故障排查常用命令
```sh
# 离线检测设备与传感器
./run.sh detect

# 构建并运行全量测试与静态校验
make verify

# 查看两个用户服务状态与实时日志
systemctl --user status sama-xw360w-lcd.service sama-xw360w-lcd-tray.service
journalctl --user -u sama-xw360w-lcd.service -n 80 --no-pager
journalctl --user -u sama-xw360w-lcd-tray.service -n 80 --no-pager
```
