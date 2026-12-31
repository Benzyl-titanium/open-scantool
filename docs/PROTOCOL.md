# 网络广播终端通信协议说明（逆向整理）

本文档整理自网络广播终端固件（`root/app/update`）与配置工具之间的明文 JSON/UDP/HTTP 交互协议，供开源社区与运维开发者参考。

## 1. 端口与传输层

| 角色 | 协议 | 默认端口 / 地址 | 说明 |
| :--- | :--- | :--- | :--- |
| 终端守护进程 (`update`) | UDP | `0.0.0.0:9528` | 监听局域网广播与单播 JSON 指令 |
| 终端组播线程 | UDP 组播 | `230.1.1.2:40001` | 组播接收指令；回复发往 `230.1.1.1:40000` |
| PC 配置工具 | UDP | `0.0.0.0:9527` | 接收设备发现响应与各类 ACK 回执 |
| 本地升级文件服务 | HTTP | `0.0.0.0:6900` | 向终端提供 `comUpgrade` 脚本与 `*.tar.bz2` 固件包 |

> **二层异网段（同交换机不同子网，免改本机 IP）关键机制**：
> 1. 终端在独立线程中加入了二层组播组 `230.1.1.2:40001`（MAC `01:00:5e:01:01:02`），同时支持接收 `scan` 与 `modify`（严格按 `id`/MAC 匹配）指令，并将结果与 ACK 直接发往 `230.1.1.1:40000`（MAC `01:00:5e:01:01:01`）。由于组播不经过 ARP 解析且不要求终端网关在线，因此即便 PC 与终端分属不同 IPv4 网段（如 `192.168.124.0/24` 与 `192.168.9.0/24`），在同二层网络中仍可完成主动发现与免改 PC 网段直接改 IP。
> 2. OpenScanTool 在所有活动网卡上通过 `IP_ADD_MEMBERSHIP` 加入 `230.1.1.1:40000`、通过 `IP_MULTICAST_IF` 逐网卡发送 `230.1.1.2:40001`、并通过逐网卡 `IP_PKTINFO` 发出 `255.255.255.255:9528`；在 Linux 下若具备 `CAP_NET_RAW`，还会额外激活纯 Go `AF_PACKET` 原始以太网帧收发引擎，彻底绕过严格 `rp_filter=1` 与无默认网关限制。
>
> **三层跨网段（L3 路由 / VLAN / VPN）关键机制**：
> 1. 终端的 `9528` 端口绑定在 `0.0.0.0`，因此**直接发送 UDP 单播包到 `<终端IP>:9528` 可以跨越路由器到达终端**。
> 2. 对于 `scan` 和 `modify`（`source: "Z"`），终端收到后**首先向发送方源 IP 的 `9527` 端口发送单播回复**，随后再发一次 `255.255.255.255:9527` 广播。
> 3. 对于 `update` 和 `execCmdLine`：
>    - 若请求中 `source == "Z"`，终端会将回执目标改写为 `255.255.255.255:9527`（无法跨路由）；
>    - 若请求中 **`source == "J"`**，终端直接将回执单播回发给 `recvfrom` 拿到的发送方 IP 与源端口！
>    - OpenScanTool 统一从已绑定的 `9527` UDP Socket 发包，因此 `scan`/`modify`/`update`/`execCmdLine` 在局域网和跨网段下都能稳定收到单播回执。

---

## 2. 指令格式

所有 UDP 报文均为 UTF-8 编码的 JSON 对象。

### 2.1 设备发现 (`scan`)

**请求（PC → 终端 `:9528`）**：
```json
{"cmd":"scan"}
```

**响应（终端 → PC `:9527`）**：
```json
{
  "cmd": "scan",
  "id": "02:01:AF:7F:C8:31",
  "mac": "02:01:AF:7F:C8:31",
  "op": "manual",
  "type": "1111",
  "version": "20240419145152",
  "ip": "192.168.0.252",
  "gw": "192.168.0.1",
  "netMask": "255.255.255.0",
  "name": "6666",
  "upgradeSvrPort": "11111",
  "autoip": "0",
  "size": "28672",
  "mqtt_server_address": "127.0.0.1",
  "mqtt_server_port": "21883",
  "sn": "ls20://0201AF7FC831",
  "vendor": "ls20",
  "sip_account": "",
  "sip_password": "",
  "sip_server_address": "",
  "sip_server_port": "",
  "sip_domain": "",
  "check_host": "114.114.114.114",
  "4g_module_info": "+usb0_if:..."
}
```

常见设备类型码：
- `1111`: 播放终端 / 音柱 (`bfzd`)
- `2222`: 壁挂面板 (`bgmb`)
- `3333`: 消防报警 (`xfbj`)
- `4444`: 寻呼话筒 (`xhht`)
- `5555`: 采播基站 (`cbjz`)
- `6666`: 主备切换 (`zbqh`)
- `7777`: 遥控点播 (`ykdb`)

---

### 2.2 修改设备参数 (`modify`)

**请求（PC → 终端 `:9528`）**：
```json
{
  "cmd": "modify",
  "id": "02:01:AF:7F:C8:31",
  "source": "Z",
  "autoip": "0",
  "ip": "192.168.10.101",
  "netMask": "255.255.255.0",
  "gw": "192.168.10.1",
  "name": "8001",
  "mqtt_server_address": "192.168.10.10",
  "mqtt_server_port": "21883"
}
```
未传入的字段在终端侧会保留 `/root/app/DeviceConfig.ini` 中的原值。终端保存后执行 `sync`，返回 ACK，延时约 300ms 后执行 `/sbin/reboot`（重启约需 30 秒）。

**回执（终端 → PC `:9527`）**：
```json
{"cmd":"modify","result":"0","id":"02:01:AF:7F:C8:31"}
```

---

### 2.3 本地 / 跨网段 HTTP 固件升级 (`update`)

**请求（PC → 终端 `:9528`）**：
```json
{
  "cmd": "update",
  "id": "02:01:AF:7F:C8:31",
  "source": "J",
  "serverIP": "192.168.10.5",
  "port": "6900",
  "targetFile": "comUpgrade",
  "fileAlias": "comUpgrade",
  "masterPackage": "bfzd.20240419145152.tar.bz2"
}
```

终端执行流程：
1. `wget -O <fileAlias> http://<serverIP>:<port>/<targetFile>`
2. 成功后返回第 1 条回执：`{"cmd":"update","result":"0","targetFile":"comUpgrade","id":"..."}`（失败则 `result` 为 `"-1"`）。
3. `chmod u+x <fileAlias>` 并运行 `/bin/sh <fileAlias> <serverIP> <masterPackage>`。
4. `comUpgrade` 脚本通过 `wget` 下载 `http://<serverIP>:6900/<masterPackage>`，校验解压并覆盖 `/root` 与 `/usr`，保留 `DeviceConfig.ini` 等配置后重启并返回退出码 `2`。
5. `update` 收到退出码 `2` 后返回第 2 条回执：`{"cmd":"update","result":"0","targetFile":"bfzd.20240419145152.tar.bz2","id":"..."}` 并执行 `/sbin/reboot`。

---

### 2.4 远程 Shell 命令执行 (`execCmdLine`)

**请求（PC → 终端 `:9528`）**：
```json
{
  "cmd": "execCmdLine",
  "id": "02:01:AF:7F:C8:31",
  "source": "J",
  "cmdLine": "echo 0 >/sys/bus/platform/devices/leds/leds/PB3/brightness; sleep 3; echo 1 >/sys/bus/platform/devices/leds/leds/PB3/brightness;"
}
```

**回执（终端 → PC）**：
```json
{
  "cmd": "execCmdLine",
  "result": "0",
  "id": "02:01:AF:7F:C8:31",
  "retInfo": "..."
}
```
