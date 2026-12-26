# 发布检查 / Publication & Iteration Checks

最近验证日期 / Latest verification: 2026-12-26 (v0.3.0)

- 目标平台 / Target: Omarchy (Arch Linux) & Debian Linux; validated with the SAMA XW360W 480×480 circular screen (`chs_5inch.dev1_rom1.88`, ROM=88).
- Go 核心构建与测试 / Go core checks (`make verify`):
  - `go build -trimpath -ldflags="-s -w" -o bin/sama-lcd ./cmd/sama-lcd` 单文件二进制构建通过
  - `go test -v ./...` 全部通过，覆盖：
    - `internal/config`：配置归一化、旧配置兼容推理、范围裁剪与原子写入
    - `internal/metrics`：`/proc/stat` CPU 差值、`/proc/meminfo` 内存、`hwmon`（`k10temp`/`coretemp`）与 RAPL 能耗回绕
    - `internal/transport`：rev C `HELLO` 严检、`ScreenOn`→`SetBrightness`→`SetOrientation` 初始化顺序、Pillow 等价旋转与局部区域编码
    - `internal/render`：3 套预置样式（`logo_carousel` / `dual_arc_cockpit` / `cyber_hud_grid`）、局部区域过渡/扫光与 DIY 8 类组件及持久化
    - `internal/tray`：ARGB32 托盘图标生成与 `com.canonical.dbusmenu` 菜单布局
    - `internal/web`：全量 REST/PNG 预览/自定义 DIY 渲染/图片上传与静态 `web_ui/` 托管
  - 静态语法检查：`node --check web_ui/app.js`、`sh -n run.sh tray.sh`、`git diff --check` 全部通过。
  - 实机服务验证：`sama-xw360w-lcd.service`（cgroup 7.5 MB / 独占 6.0 MB）与 `sama-xw360w-lcd-tray.service`（cgroup 3.5 MB / 独占 2.9 MB）稳定运行，管理页面 `Super+W` 关闭后 `sama-lcd web` 3 秒内自动退出释放内存。
- 本机排除内容 / Local excluded files: `bin/`、`config.json`、`user_data/`（saved DIY layouts & uploaded images）、`log.log`、`preview*.png`、`captures/*`、`assets/themes/official/` 均已通过 `.gitignore` 排除。

## 复现测试 / Reproduce checks

```sh
make verify
```

## 保留运行目录 / Keep the runtime directory

`sama-xw360w-lcd.service` 与 `sama-xw360w-lcd-tray.service` 直接执行本仓库下的 `run.sh` 和 `tray.sh`（启动 `bin/sama-lcd`），用户配置 `config.json` 与 DIY 数据 `user_data/` 也保存在仓库目录中。
