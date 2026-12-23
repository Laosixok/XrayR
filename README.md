# XrayR

当前源码版本为 **1.0.3**。支持 SSPanel-Metron 对接、VLESS WS/WSS 双入口、AnyTLS 和 Hysteria2。

[下载 1.0.3](https://github.com/Laosixok/XrayR/releases/tag/1.0.3) · [历史版本](https://github.com/Laosixok/XrayR/releases) · [Cloudflare WS/WSS 部署说明](docs/Cloudflare.md) · [SSPanel-Metron 配置说明](docs/SSPanel-Metron.md) · [维护与来源声明](NOTICE.md)

[![](https://img.shields.io/badge/TgChat-@XrayR讨论-blue.svg)](https://t.me/XrayR_project)
[![](https://img.shields.io/badge/Channel-@XrayR通知-blue.svg)](https://t.me/XrayR_channel)
![](https://img.shields.io/github/stars/XrayR-project/XrayR)
![](https://img.shields.io/github/forks/XrayR-project/XrayR)
![](https://github.com/XrayR-project/XrayR/actions/workflows/release.yml/badge.svg)
![](https://github.com/XrayR-project/XrayR/actions/workflows/docker.yml/badge.svg)
[![Github All Releases](https://img.shields.io/github/downloads/XrayR-project/XrayR/total.svg)]()


[English](https://github.com/XrayR-project/XrayR/blob/master/README-en.md)|[Iranian](https://github.com/XrayR-project/XrayR/blob/master/README_Fa.md)|[Vietnamese](https://github.com/XrayR-project/XrayR/blob/master/README-vi.md)

A Xray backend framework that can easily support many panels.

一个基于Xray的后端框架，支持V2ay,Trojan,Shadowsocks协议，极易扩展，支持多面板对接。

如果您喜欢本项目，可以右上角点个star+watch，持续关注本项目的进展。

使用教程：[详细使用教程](https://xrayr-project.github.io/XrayR-doc/)


## 免责声明

本仓库是个人维护的 XrayR 分支，源码版本为 1.0.3，用于学习与自用。项目继承原 XrayR，并固定复用 XrayRP 的 AnyTLS、Hysteria2 运行时。本分支不代表原项目或相关依赖的官方发行。软件按原有许可证及依赖许可证提供，不承诺可用性或适用性。来源及许可证说明见 [NOTICE.md](NOTICE.md) 与 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。

## 功能与协议

| 协议 | SSPanel-Metron 对接 | 说明 |
|---|---|---|
| VMess / VLESS | 支持 | VLESS 可同时提供 WS 80 与 WSS 443 入口 |
| Trojan | 支持 | 配置 TLS 证书 |
| Shadowsocks | 支持 | 兼容旧式承载账号与用户配置 |
| AnyTLS | 支持 | sort=18，UUID 认证，可下发 padding_scheme |
| Hysteria2 | 支持 | sort=17，使用 UDP，可配置 salamander 混淆 |

支持用户同步、流量上报、在线 IP 限制、用户限速、审计规则和证书配置。
同一 VLESS 节点的 WS/WSS 双入口共用用户及流量统计。
WS/WSS 源站入站不强制校验 HTTP Host，以兼容旧版节点；仍校验 WS 路径和用户 UUID。
Cloudflare 等 CDN 的域名路由与客户端 TLS SNI、证书要求仍需正确配置。
1.0.3 新增 [Cloudflare 明文 WS 客户端 IP 识别](docs/Cloudflare.md#ws-配置)，由 Worker 为每次握手签名，适用于 80、2082 等 Cloudflare 支持的 HTTP 端口。沿用 1.0.2 的 WSS 配置。两项功能独立、默认关闭，升级后需另行配置 WS 才能识别其客户端 IP。WS 签名不加密传输。
面板接口保持兼容，原 XrayR 0.9.0 后端无需一起升级。
其他面板保留原有适配能力；新协议目前以 SSPanel-Metron 对接为准。

## 安装

### 一键安装或升级（Linux amd64 / systemd）

适用于 Linux x86_64、systemd 和标准安装路径 `/usr/local/XrayR/XrayR`。从 0.9.0 或 1.0.x 升级无需卸载。先备份程序、配置、证书和服务文件，低峰期选一台验证，通过后再逐台升级。**运行中的节点默认会重启，连接会短暂中断。**

使用 root 在可信目录执行。以下命令将安装脚本和程序都固定为 1.0.3，下载失败或文件为空时不会执行。已安装本分支新版菜单的节点也可运行 `xrayr update 1.0.3`。

```bash
curl -fsSL https://raw.githubusercontent.com/Laosixok/XrayR/1.0.3/install.sh -o install-1.0.3.sh && test -s install-1.0.3.sh && bash install-1.0.3.sh --version 1.0.3
```

`curl` 需预先可用。脚本会通过 apt-get、dnf 或 yum 补齐缺少的依赖，检查剩余空间、程序包 SHA-256 和程序版本。容器及自定义程序路径请沿用原部署方式。

没有 GitHub 网络访问时，可将 ZIP 与 `SHA256SUMS` 放在同一目录，按[本地包升级步骤](docs/Cloudflare.md#使用本地升级包)先校验再运行包内的 `install.sh --version 1.0.3 --local-dir 目录`。该方式不联网、不调用系统包管理器，需预装基础命令和 unzip。两种方式共用配置保护与重启检查。

### 升级时的配置与回退

- 已有目录权限、`/etc/XrayR/config.yml`、证书、路由、已有数据文件和开机自启状态保持不变。脚本补齐缺失的辅助文件，兼容旧服务的 `-config` 启动参数，并更新管理菜单。**不要用压缩包中的模板覆盖现有配置。**
- 运行中的服务重启后，脚本每 2 秒检查一次服务状态，共检查 10 秒。能读取主进程 PID 时还会检查其是否稳定。重启或检查失败时，脚本尝试恢复旧程序及原有启动参数，并重新启动旧版。请核对退出信息和服务日志。成功后清理临时副本，不保留长期备份。
- 在命令末尾加 `--no-restart` 可延后重启，当前进程继续运行旧版。原先停止的服务保持停止。后续手动启动或重启不受上述启动检查和自动回退保护。
- 升级不会新增 WSS 入口，也不会自动开启 [Cloudflare 真实 IP 识别](docs/Cloudflare.md)。启动检查无法验证实际连接和面板上报。请用测试账号连接节点，核对流量与在线 IP 后再升级下一台。

### Cloudflare 节点选用真实 IP 识别

- 直连节点无需配置。1.0.2 已配置的 WSS 令牌、请求头规则、证书和端口继续生效。
- 明文 WS 需要[部署 Worker](docs/Cloudflare.md#ws-配置)，并将配对公钥加到该节点已有的 `ControllerConfig`。一个 Worker 可以管理多个节点。只为需要识别的 HTTP 域名及路径设置 Route，在 `XRAYR_WS_ENDPOINTS` 中填写客户端实际访问的端口。
- 私钥只填 Worker Secret。不要向明文 WS 发送原来的 WSS 静态令牌。等用户同步后再试连，确认在线 IP 和上下行统计，再逐台升级。

### 首次安装

脚本设置开机自启，首次安装后需手动启动。默认模板包含 Shadowsocks 和 VLESS 双节点，沿用历史 WSS 第二端口 **8443**。仅需 VLESS 时可加 `--template ws-tls`，其示例使用 WS 80 和 WSS 443。AnyTLS / Hysteria2 可加 `--template protocols`。这些选项只影响首次生成的配置。

编辑 `/etc/XrayR/config.yml`，填写面板信息并放置证书，然后运行以下命令。

```bash
sudo systemctl start XrayR.service
sudo journalctl -u XrayR.service -f
```

### 管理菜单

安装完成后执行 `sudo xrayr` 或 `sudo XrayR` 打开菜单。支持安装、更新、卸载、
编辑配置、启动/停止/重启、状态、日志、开机自启、版本查询和更新管理脚本。
主程序独立保存在 `/usr/local/XrayR/XrayR`，systemd 直接调用它。

已装主程序但缺少菜单时，可单独下载当前管理脚本，保留现有主程序。

```bash
curl -fsSL https://raw.githubusercontent.com/Laosixok/XrayR/1.0.3/install.sh -o install-1.0.3.sh && test -s install-1.0.3.sh && sudo bash install-1.0.3.sh --menu-only
sudo xrayr
```

常用命令包括 `xrayr restart`、`xrayr log`、`xrayr update` 和 `xrayr update-shell`。新版菜单支持 `xrayr update 1.0.3` 和 `xrayr update 1.0.3 --no-restart`。菜单升级从 master 获取安装脚本，需同时固定脚本和程序版本时请用上方一键命令。
管理菜单沿用原版 0–15 项编号和流程，包括 BBR 工具、配置生成及放行端口。
确认操作支持 `yes/no`、`y/n`（大小写均可）；卸载会同时删除配置和证书，生成配置前会备份。
BBR 与放行所有端口仅在选择对应菜单并确认后执行。

### Docker 安装

使用仓库中的 Dockerfile 和 Compose 在本地构建，无需依赖预发布镜像。
完整步骤、配置挂载、证书和 UDP 设置见 [Docker 安装教程](docs/docker.md)。

### 手动安装或编译

首次手动安装时，从 [1.0.3 发布页](https://github.com/Laosixok/XrayR/releases/tag/1.0.3) 下载 `XrayR-linux-amd64.zip` 与 `SHA256SUMS`，在空目录校验后解压。

```bash
sha256sum -c SHA256SUMS && unzip XrayR-linux-amd64.zip
```

编辑 `config.yml` 并配置证书后执行 `./XrayR --config config.yml`。从源码编译需要 Go 1.27.4 或更新版本。

```bash
git clone --branch 1.0.3 https://github.com/Laosixok/XrayR.git
cd XrayR
go build -trimpath -ldflags "-s -w" -o XrayR .
./XrayR --config /etc/XrayR/config.yml
```

## 配置文件及详细使用教程

[详细使用教程](https://xrayr-project.github.io/XrayR-doc/)

## Thanks

* [Project X](https://github.com/XTLS/)
* [V2Fly](https://github.com/v2fly)
* [VNet-V2ray](https://github.com/ProxyPanel/VNet-V2ray)
* [Air-Universe](https://github.com/crossfw/Air-Universe)

## Licence

[Mozilla Public License Version 2.0](https://github.com/XrayR-project/XrayR/blob/master/LICENSE)

## Telgram

[XrayR后端讨论](https://t.me/XrayR_project)

[XrayR通知](https://t.me/XrayR_channel)

## Stargazers over time

[![Stargazers over time](https://starchart.cc/XrayR-project/XrayR.svg)](https://starchart.cc/XrayR-project/XrayR)


