# 安装与服务部署说明 / Packaging & Service Deployment

本目录包含面向 Linux（Omarchy / Arch Linux 与 Debian）的 udev 规则、systemd 用户服务单元和桌面入口示例。

## 文件清单

| 文件 | 用途 |
| --- | --- |
| `70-sama-xw360w-lcd.rules` | 精确匹配水冷显示口（`1d6b:0121` / `20080411`）与唤醒口（`1a86:ca21` / `CT21INCH`）的 `TAG+="uaccess"` 权限规则 |
| `71-sama-cpu-power.rules` | 可选：开放 RAPL `energy_uj` 只读权限以采集 CPU 封装功耗 |
| `asus-ec-sensors.conf` | 可选：ASUS 主板 EC 传感器模块加载配置（用于读取水泵 `CPU_Opt` RPM） |
| `sama-xw360w-lcd.service` | 水冷屏主显示 systemd 用户服务（运行 `./run.sh run`，支持配置热重载） |
| `sama-xw360w-lcd-tray.service` | 系统托盘与本地管理后台 systemd 用户服务（运行 `./tray.sh`） |
| `sama-xw360w-lcd-manager.desktop` | 应用启动器入口（直接打开 Web 管理页面与 DIY 编辑器） |
| `io.github.renping.SamaThemePicker.desktop` | 兼容保留的旧版 GTK 官方主题选择器桌面入口 |

## 安装与启用

> 其他机器部署时请先核对仓库绝对路径与目标 USB 设备身份，不要照搬不同机器路径。
> 在管理页面的「服务与启动」标签页中，也可以点击 **「安装/同步服务文件」** 自动按当前仓库路径写入 `~/.config/systemd/user/` 并执行 `daemon-reload`。

```sh
# 1. 安装 udev 规则（仅需一次）
sudo cp packaging/70-sama-xw360w-lcd.rules /etc/udev/rules.d/
sudo udevadm control --reload-rules
sudo udevadm trigger --action=add --settle -s tty

# 2. 安装并启用水冷屏主服务 + 系统托盘服务
mkdir -p ~/.config/systemd/user
ln -sf "$PWD/packaging/sama-xw360w-lcd.service" ~/.config/systemd/user/sama-xw360w-lcd.service
ln -sf "$PWD/packaging/sama-xw360w-lcd-tray.service" ~/.config/systemd/user/sama-xw360w-lcd-tray.service
systemctl --user daemon-reload
systemctl --user enable --now sama-xw360w-lcd.service sama-xw360w-lcd-tray.service
```

## 停止与完整回退

```sh
systemctl --user disable --now sama-xw360w-lcd.service sama-xw360w-lcd-tray.service
rm -f ~/.config/systemd/user/sama-xw360w-lcd.service ~/.config/systemd/user/sama-xw360w-lcd-tray.service
systemctl --user daemon-reload
```

如需撤销 udev 权限规则：删除 `/etc/udev/rules.d/70-sama-xw360w-lcd.rules`（以及可选的 `71-sama-cpu-power.rules`），执行 `sudo udevadm control --reload-rules` 后重新触发或重插 USB。
