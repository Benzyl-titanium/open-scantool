# OpenScanTool

[![Release](https://img.shields.io/github/v/release/Benzyl-titanium/open-scantool?style=flat-square)](https://github.com/Benzyl-titanium/open-scantool/releases/latest)
[![Downloads](https://img.shields.io/github/downloads/Benzyl-titanium/open-scantool/total?style=flat-square)](https://github.com/Benzyl-titanium/open-scantool/releases)
[![Platforms](https://img.shields.io/badge/Platform-Linux%20%7C%20Windows%20%7C%20macOS-0ea5e9?style=flat-square)](#下载与安装)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?style=flat-square&logo=go)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/License-MIT-22c55e?style=flat-square)](LICENSE)

开源、跨平台的网络广播终端发现、**二层异网段免改 IP 扫描与配网**、三层跨网段访问、批量配置、本地 HTTP 固件升级与免 SSH 远程终端运维工具（Go + Wails v2 原生桌面 GUI，附带零依赖通用 Web / CLI 单文件版）。

---

## 下载与安装

前往 [**Releases 页面**](https://github.com/Benzyl-titanium/open-scantool/releases/latest) 直接下载对应平台预编译包，无需安装运行环境：

| 平台 | 推荐下载文件 | 说明 |
| :--- | :--- | :--- |
| **Linux 桌面版 (x86_64)** | `open-scantool-desktop-*-linux-amd64.tar.gz` | 原生 GTK3 / WebKitGTK 桌面窗口，内含 `.desktop` 与应用图标 |
| **Windows 桌面版 (x86_64)** | `open-scantool-desktop-*-windows-amd64.exe` | 原生 WebView2 桌面窗口，单文件双击即用（Win10/11 开箱即用） |
| **macOS (Apple Silicon M1–M4)** | `open-scantool-app-*-macos-arm64.tar.gz` | 解压得到 `OpenScanTool.app` |
| **macOS (Intel)** | `open-scantool-app-*-macos-amd64.tar.gz` | 解压得到 `OpenScanTool.app` |
| **Linux 零依赖通用版 (x86_64 / ARM64)** | `open-scantool-web-*-linux-amd64` / `linux-arm64` | `CGO_ENABLED=0` 静态单文件，无桌面 / 无 WebKit / 麒麟 / 统信 / ARM64 直接运行 |
| **macOS / Windows 通用 Web+CLI 版** | `open-scantool-web-*-darwin-*` / `windows-amd64.exe` | 浏览器可视化界面 + 纯命令行自动化模式 |

### 各平台快速启动

- **Linux 桌面版**：
  ```bash
  tar -xzf open-scantool-desktop-*-linux-amd64.tar.gz
  cd open-scantool-*-linux-amd64
  ./open-scantool
  ```
  > 若极简 Linux 发行版未安装 `webkit2gtk-4.1`，请直接使用零依赖的 `open-scantool-web-*-linux-*`。

- **Windows 桌面版**：直接双击 `open-scantool-desktop-*-windows-amd64.exe` 运行；首次运行若弹出 Windows 防火墙提示，请点击“允许访问”（用于接收 UDP `9527` 回执与提供 HTTP `6900` 固件下载）。

- **macOS**：解压后若首次打开提示“无法验证开发者”，在终端执行一次解除隔离属性即可：
  ```bash
  xattr -dr com.apple.quarantine OpenScanTool.app
  open OpenScanTool.app
  ```

---

## 核心功能与使用指南

### 1. 二层异网段免改 IP 发现与跨网段自定义扫描
- **二层异网段主动探测与直接改 IP（无需修改电脑网段）**：
  - 当电脑与终端位于同一二层局域网/交换机但不在同一网段时（例如电脑为 `192.168.124.0/24`，终端为 `192.168.9.0/24`），无需给电脑临时改 IP 或添加辅助 IP，直接点击 **「仅局域网」** 或 **「扫描全部」** 即可主动发现！
  - 底层结合全网卡二层组播（`230.1.1.2:40001` → `230.1.1.1:40000`，不依赖 ARP 与终端网关在线）与逐网卡有限广播（`255.255.255.255:9528`，Linux 下通过 `IP_PKTINFO` 免 root 定向发包）双通道双脉冲探测，发现后表格自动标记为 **`二层异网段`**。
  - **发现后可直接改 IP**：选中 **`二层异网段`** 设备点击 **「配置」**，按设备 MAC 精确通过二层组播/广播下发新 IP 或启用 DHCP，全程无需调整电脑网络配置。
  - **Linux 增强模式（可选）**：普通用户免 root 即可在常见桌面环境开箱使用；若处于无默认网关直连网线、网卡未配 IP 或系统启用了严格 `rp_filter=1` 的环境，可执行一次以下命令激活内置纯 Go `AF_PACKET` 二层原始帧引擎（零 `libpcap` 依赖）：
    ```bash
    sudo setcap cap_net_raw+ep ./open-scantool
    ```
- **一键扫描**：顶部提供 **扫描全部**、**仅局域网**、**仅跨网段** 三种模式。
- **临时快捷探测**：直接在顶部输入框填入 IP 范围或网段回车即扫，支持：
  - IP 范围：`192.168.10.1-192.168.10.254`、`10.0.1.1-10.0.2.50`
  - CIDR 网段：`192.168.10.0/24`、`10.20.0.0/22`
  - 单个 IP 或逗号组合：`172.16.1.88, 192.168.20.10-30`
- **自定义网段与网卡弹窗**：在 **「设备管理」** 右侧点击 **「自定义网段」** 打开弹窗，上方按 **起始 IP 至 结束 IP**（如 `192.168.10.1` 至 `192.168.10.254`）添加并勾选跨网段范围，下方勾选用于局域网广播的物理网卡（避开 Docker / VMware 虚拟网卡干扰），点击扫描后自动关闭弹窗并在设备管理中展示结果。
- **完整本地持久化与在线区分**：已扫描设备列表、自定义 IP 范围、网卡选择、深浅主题、常用运维命令与历史、升级任务记录及运行日志均自动原子保存至用户配置目录（如 `~/.config/open-scantool/`）；重启后自动区分 **本次在线（绿点）** 与 **历史缓存（灰点）**，支持单条移除缓存设备、点击表头排序、**单击 IP / 网关 / MAC / 序列号 / MQTT 一键复制** 与同步列顺序导出 CSV。

### 2. 单机与批量配置
- 在设备列表勾选 **1 台**设备点击 **「配置 / 批量配置」**：完整编辑 IP、子网掩码、网关、编号、DHCP（启用/禁用）、MQTT、SIP 及心跳检测主机（`check_host`）；启用 DHCP 时自动置灰静态 IP 字段，并提供 **「填入本机同网段」** 一键拉回二层异网段设备。
- 勾选 **多台**设备：
  - 支持批量切换 **DHCP（启用/禁用）**；
  - 或在静态模式下勾选 **IP 逐台递增 (+1)**，实时预览每台终端将分配的新 IP；
  - 留空的字段会保留终端原有配置，不会误覆盖 `secret` / `SIP` 等参数。

### 3. 本地 / 跨网段 HTTP 固件升级
1. 在 **「固件升级」** 页面点击 **「添加固件文件」**，导入升级脚本 `comUpgrade` 与对应机型固件包（如 `bfzd.*.tar.bz2`、`xhht.*.tar.bz2`）。
2. 在 **「设备管理」** 勾选待升级终端后切回升级页，系统会自动匹配同机型固件包并实时校验防刷错（若存在机型不匹配或包含「二层异网段」设备将弹窗明确拦截提醒），点击 **「自动探测」** 获取到达目标终端的本机路由出口 IP。
3. 点击 **「开始升级所选终端」**，下方任务表实时显示 `comUpgrade` 与主固件包的 HTTP 下载百分比及终端安装回执。

> **防火墙提示**：请确保运行 OpenScanTool 的主机放行入站 **UDP `9527`**（接收终端回执）和 **TCP `6900`**（供终端 `wget` 下载固件包，可在设置页修改端口）。

### 4. 免 SSH 远程运维终端与 4G 模块复位
- 通过终端固件自带的 UDP `9528` (`execCmdLine`) 通道提供 **SSH 风格远程终端工作台**，**无需知道 SSH 密码**即可跨网段单机或批量运维：
  - **类 SSH 交互体验**：保留会话输出历史、底部内联 `root@设备:~#` 命令行、`↑`/`↓` 翻阅持久化命令历史、`Ctrl+L`/`clear` 清屏、支持 `cd` 切换工作目录，以及一键复制/导出终端日志。
  - **分类常用命令库 + 自定义命令**：右侧内置「设备与系统」「网络诊断」「4G 模块运维」「维护与控制」四大类近 20 条运维命令，支持搜索、一键填入编辑或立即执行（高危命令带二次确认），并可添加持久化自定义快捷命令。
  - **一键重启 4G 模块 (PB3)**：远程控制主板 `PB3` 引脚断电 3 秒再上电，解决高杆/户外音柱 4G 掉线死机问题；点击设备行 **「详情」** 可查看解析后的 `usb0` IP、4G 联网状态与原始诊断日志。

---

## 零依赖 Web / CLI 模式

`open-scantool-web` 静态编译无任何动态库依赖，适合无桌面 Linux 服务器、跳板机、ARM64 设备或自动化运维脚本：

```bash
# 启动内置 Web UI（默认监听 127.0.0.1:19527 并自动打开浏览器）
./open-scantool-web

# 在无桌面 Linux 服务器后台运行，供局域网浏览器远程操作
./open-scantool-web -listen 0.0.0.0:19527 -open=false

# 纯命令行跨网段扫描
./open-scantool-web -scan 192.168.10.0/24

# 命令行扫描全部（局域网 + 已保存跨网段）并输出 JSON
./open-scantool-web -scan all -json
```

---

## 通信协议与安全提醒

- 完整逆向协议规范见 [**docs/PROTOCOL.md**](docs/PROTOCOL.md)（包含 UDP `9527`/`9528`、组播 `230.1.1.x`、`source: "J"` 跨网段单播回执原理及 JSON 字段定义）。
- **安全提醒**：网络广播终端固件的 UDP `9528` 端口默认**无密码认证**，任何网络可达的主机均可触发配置修改与 `root` 权限远程命令。生产部署请务必将终端置于隔离内网、管理 VLAN 或受控 VPN 内，**切勿暴露到公网**。

---

## 从源码构建与开发

### 环境要求
- Go 1.24+
- 构建桌面版需安装 [Wails v2](https://wails.io/)：`go install github.com/wailsapp/wails/v2/cmd/wails@latest`
- Linux 桌面版编译依赖 `gtk3` 与 `webkit2gtk-4.1`（Ubuntu 24.04 / Arch Linux）

### 本地编译与测试

```bash
# 1. 运行单元测试（含模拟终端端到端协议测试）
go test -v ./...

# 2. 一键构建 Linux 桌面版 + Windows 桌面版 (.exe) + 全平台 Web/CLI + macOS .app
./scripts/build-release.sh

# 3. 在 macOS 上编译原生 WKWebView Universal (.app / .dmg)
wails build -platform darwin/universal -clean
```

### 无硬件模拟调试
没有实体广播终端时，可启动内置模拟器测试扫描、改 IP、HTTP 升级与远程命令全流程：

```bash
go run ./cmd/mockdev -bind 127.0.0.1 -port 9528 -name 8001
```

随后在 OpenScanTool 顶部快捷框输入 `127.0.0.1` 点击 **「定向探测」** 即可体验完整功能。

### 启用 GitHub Actions 自动多平台发布
仓库已附带完整的 CI 发布模板 [`packaging/github-workflows/release.yml`](packaging/github-workflows/release.yml)。将其复制到 `.github/workflows/release.yml` 后，每次推送 `v*` 标签（如 `git tag v1.0.1 && git push --tags`），GitHub Actions 会自动在 Linux (amd64/arm64)、macOS (Universal `.dmg`) 与 Windows runner 上编译并自动发布 Release。

---

## 目录结构

```text
open-scantool/
├── main.go                                 # Wails v2 原生桌面 GUI 入口
├── app.go                                  # Wails Go 绑定层
├── cmd/
│   ├── web/                                # 零依赖通用 Web UI + CLI 入口 (CGO_ENABLED=0)
│   └── mockdev/                            # 模拟广播终端（开发与演示用）
├── frontend/dist/                          # 零构建内嵌前端（桌面 GUI 与 Web 模式共用）
├── internal/
│   ├── protocol/                           # 终端 JSON/UDP 协议编解码与单测
│   ├── subnet/                             # CIDR/IP 范围解析、多网卡枚举、出口 IP 探测
│   ├── scanner/                            # 多网卡广播/组播与限速并发跨网段扫描引擎
│   ├── upgrader/                           # 内置 HTTP 6900 固件服务与实时进度追踪
│   ├── config/                             # 持久化配置管理
│   └── service/                            # 统一业务服务层
├── docs/PROTOCOL.md                        # 终端通信协议逆向文档
├── packaging/
│   ├── linux/open-scantool.desktop         # Linux 桌面启动项
│   └── github-workflows/release.yml        # GitHub Actions 多平台发布工作流模板
└── scripts/build-release.sh                # 一键跨平台编译打包脚本
```

## 开源协议

本项目采用 [MIT License](LICENSE) 开源，欢迎提交 Issue 与 Pull Request。
