# 分阶段结果与回退

| 阶段 | 当前结果 | 未确认事项 | 回退 |
| --- | --- | --- | --- |
| A 只读识别 | by-id 链接、USB 身份、接口、Tctl 与 `/proc/stat` 已核对 | Windows Hardware Ids 与物理冷头的独立交叉确认 | 无设备改动 |
| B 协议确认 | 上游 rev C 固定提交与 GPL 许可已审查；本机 `HELLO` 返回 `chs_5inch.dev1_rom1.88` | 固件底层细节 | 关闭串口即可 |
| C 最小试屏 | 静态画面、前台连续显示、背光点亮与休眠唤醒均已验证 | 跨系统长时间连续运行边界场景 | 停止程序 |
| D 样式与 Omarchy 适配 | 完成 Omarchy/Arch 适配、~17.6 FPS 局部刷新与 Logo 轮播仪表盘 | 更多主题配色联动 | 切回简洁画面 |
| E 自动启动 | 精确 udev 规则与 `systemd --user` 常驻服务已生效；空 HELLO 限次重试与 `SIGTERM` 优雅退出已验证 | 跨系统重启后的长期稳定性观察 | 禁用用户服务并删除规则 |
| F 托盘、管理控制台与 DIY（v0.2.0） | 新增 `StatusNotifierItem` 托盘服务、本地 Web 管理后台（刷新频率与服务启动配置）、3 套预置样式、可视化 DIY 编辑器与配置热重载；37 项离线与 HTTP 集成测试通过 | 实体桌面托盘图标点击与物理圆屏 3 套新样式目视验收 | 停止托盘服务并回切 `logo_carousel` |
| G Go 核心重写与低内存优化（v0.3.0） | 使用 Go 1.27 重写全部核心服务、渲染/DIY 引擎、Web API 与纯 Go D-Bus 托盘，彻底移除废弃 Python 代码并将静态前端迁至 `web_ui/`；实机总独占内存降至 ~9 MB（PSS 18.5 MB） | 后续可拆分独立极简托盘二进制或扩展脏矩形局部刷新 | 切回 `v0.2.0` 标签 |

当前系统级改动集中在：
- `/etc/udev/rules.d/70-sama-xw360w-lcd.rules`（以及可选的 `71-sama-cpu-power.rules`）
- `~/.config/systemd/user/sama-xw360w-lcd.service` 与 `~/.config/systemd/user/sama-xw360w-lcd-tray.service`

完整安装与回退命令见 [packaging/README.md](../packaging/README.md) 与根目录 [README.md](../README.md)。
