# OpenScanTool

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

开源、跨平台的网络广播终端发现、**跨网段访问**、批量配置、本地 HTTP 固件升级与远程运维工具（Go + Wails 原生桌面 GUI，附带零依赖通用 Web/CLI 版本）。

用于替代仅支持 Windows 且无法跨网段、多网卡易冲突的传统 Qt5 `ScanTool.exe`。

---

## 核心特性

- **真正跨平台桌面 GUI**：支持 **Linux (x86_64 / ARM64)**、**Windows (x86_64)**、**macOS (Intel / Apple Silicon)** 原生窗口运行；另提供零动态库依赖的 `open-scantool-web`（单文件 Web UI + CLI），无桌面服务器与国产信创环境也可直接运行。
- **跨网段自定义扫描**：
  - 支持自由添加/持久化保存多个自定义跨网段目标：**CIDR 网段**（如 `192.168.10.0/24`、`10.20.0.0/22`）、**IP 范围**（如 `192.168.10.1-254` 或 `10.0.1.1-10.0.2.50`）、**单 IP** 或逗号组合；
  - 顶部支持临时快捷跨网段探测，内置可调并发与发包速率限制，避免压垮交换机/路由器；
  - 通过单播协议与单 Socket 绑定 `:9527`，实现跨 L3 路由 / VLAN / VPN 的设备发现、参数配置、固件升级与命令执行全流程回执。
- **多网卡可控局域网发现**：自动列出全部活动 IPv4 网卡，可勾选指定网卡屏蔽 Docker / VMware / 虚拟网卡干扰，同时支持广播与 `230.1.1.x` 组播。
- **单机与批量配网**：支持单设备完整参数编辑（IP / 网关 / 掩码 / DHCP / 编号 / MQTT / SIP / 心跳主机），以及多设备批量 DHCP 或**静态 IP 逐台 +1 递增分配**（带实时预览）。
- **本地 / 跨网段 HTTP 固件升级**：内置 HTTP 固件仓库（默认 `:6900`，支持非 6900 端口时自动动态适配 `comUpgrade` 脚本），自动路由探测本机出口 IP（也可手动指定 VPN/NAT IP），实时显示终端下载百分比与安装回执，**不依赖外部远程升级服务器**。
- **远程运维与 4G 模块诊断**：内置 4G 诊断解析、一键重启 4G 模块（PB3）、重启终端与多设备并发 Shell 命令执行。
- **完全离线运行**：前端资源全部通过 `embed.FS` 内嵌进二进制文件，无任何外部 CDN 依赖，适合工业内网与隔离局域网。

---

## 快速构建与运行

### 1. 环境准备

- Go 1.24+
- 桌面版构建需要 [Wails v2](https://wails.io/)（`go install github.com/wailsapp/wails/v2/cmd/wails@latest`）
- Linux 构建桌面 GUI 需要 `gtk3` 与 `webkit2gtk`（Ubuntu 24.04 / Arch Linux 使用 `webkit2gtk-4.1` 并加 `-tags webkit2_41`）

### 2. 一键构建全平台产物

```bash
# 运行单元测试（包含模拟终端端到端协议测试）
go test -v ./...

# 构建本机 Linux 原生桌面 GUI + Windows 原生桌面 GUI (.exe) + 全平台零依赖 Web/CLI (Linux/macOS/Windows)
./scripts/build-release.sh
```

构建产物输出在 `dist/` 目录中。

### 3. 在 macOS 上构建原生 `.app` / `.dmg`

```bash
wails build -platform darwin/universal -clean
```

本项目已自带 [`packaging/github-workflows/release.yml`](packaging/github-workflows/release.yml)（复制到 `.github/workflows/release.yml` 即可启用），推送 Git 标签（如 `git tag v1.0.0 && git push --tags`）后，GitHub Actions 会自动在 Linux / macOS / Windows 官方 runner 上编译并打包发布全部平台的桌面安装包与通用二进制。

### 4. 零依赖通用 Web / CLI 模式

适用于无桌面环境、无 WebKitGTK 依赖的极简 Linux 发行版、ARM64 设备或脚本自动化：

```bash
# 启动 Web UI（默认监听 http://127.0.0.1:19527 并自动打开浏览器）
./open-scantool-web

# 无桌面服务器后台监听，允许局域网浏览器访问
./open-scantool-web -listen 0.0.0.0:19527 -open=false

# 纯命令行跨网段扫描（支持 JSON 输出）
./open-scantool-web -scan 192.168.10.0/24
./open-scantool-web -scan all -json
```

### 5. 无硬件模拟调试

内置终端模拟器 `cmd/mockdev`，可用于本地测试扫描、配网、升级和远程命令：

```bash
go run ./cmd/mockdev -bind 127.0.0.1 -port 9528 -name 8001
```

随后在 OpenScanTool 顶部快捷输入框输入 `127.0.0.1` 点击“定向探测”即可体验完整流程。

---

## 目录结构

```text
open-scantool/
├── main.go                     # Wails v2 原生桌面 GUI 入口
├── app.go                      # Wails Go 绑定接口
├── cmd/
│   ├── web/                    # 零依赖通用 Web UI + CLI 入口 (CGO_ENABLED=0)
│   └── mockdev/                # 模拟广播终端（开发与演示用）
├── frontend/dist/              # 零构建内嵌前端（桌面与 Web 模式共用）
├── internal/
│   ├── protocol/               # 终端 JSON/UDP 协议编解码
│   ├── subnet/                 # CIDR / IP 范围解析、多网卡枚举、出口 IP 探测
│   ├── scanner/                # 多网卡广播/组播与限速并发跨网段扫描引擎
│   ├── upgrader/               # 内置 HTTP 6900 固件服务与下载进度追踪
│   ├── config/                 # 持久化配置存储
│   └── service/                # 统一业务服务层
├── docs/PROTOCOL.md            # 终端通信协议逆向文档
├── packaging/                  # Linux .desktop / macOS 打包辅助文件
├── scripts/build-release.sh    # 一键跨平台打包脚本
└── .github/workflows/          # GitHub Actions 多平台自动编译发布
```

## 开源协议

基于 [MIT License](LICENSE) 开源。欢迎提交 Issue 与 Pull Request！
