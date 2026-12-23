# Cloudflare 直连 XrayR 的 WSS 客户端 IP 识别

XrayR 1.0.2 可在 WSS 握手时识别客户端连接 Cloudflare 时使用的公网 IP，用于在线 IP 统计和限制。功能默认关闭。现有客户端和 SSPanel-Metron 面板无需改动。

| 现有入口 | 启用后的行为 |
| --- | --- |
| 单 WSS 443 | 保留原有 TLS 和证书配置，无需添加第二个端口 |
| [VLESS 双入口](SSPanel-Metron.md)，WS 80 + WSS 443 | 保留 `WSAdditionalTLSPort: 443`。仅 443 启用识别，80 完全沿用原有 WS 内核逻辑 |

表中采用 VLESS 双入口示例端口。历史默认双节点模板的 WSS 第二端口是 **8443**。保留节点现有监听端口，核实 Cloudflare 的 HTTPS 回源端口与它一致。第 3 步中的端口匹配客户端访问 Cloudflare 的端口，两者可以不同。

## 一键升级到 1.0.2

已运行 1.0.2 的节点直接从第 1 步开始。标准路径的 Linux x86_64 / systemd 节点可选下列在线命令或本地升级包。请先备份程序、服务文件、配置和证书，低峰期逐台验证。**升级程序不会自动开启真实 IP 识别。**

使用 root 在可信目录执行。安装脚本和程序均固定为 1.0.2。

```bash
curl -fsSL https://raw.githubusercontent.com/Laosixok/XrayR/1.0.2/install.sh -o install-1.0.2.sh && test -s install-1.0.2.sh && bash install-1.0.2.sh --version 1.0.2
```

脚本保留已有目录权限、配置、证书和路由。运行中的服务默认重启并接受 10 秒启动检查，失败时尝试恢复旧程序和原启动参数。成功后清理临时副本。检查服务状态无法确认实际连接和上报是否正常。

如需延后重启，在命令末尾加 `--no-restart`。旧进程会继续运行，原先停止的服务也会保持停止。手动重启不会触发安装脚本的启动检查和回退。使用新版菜单也可执行 `xrayr update 1.0.2 --no-restart`，该方式从 master 获取安装脚本。

## 使用本地升级包

离线升级时，从可信渠道取得 [1.0.2 发布页](https://github.com/Laosixok/XrayR/releases/tag/1.0.2) 的 `XrayR-linux-amd64.zip` 和 `SHA256SUMS`。确认服务直接使用 `/usr/local/XrayR/XrayR`，没有自定义程序符号链接。使用 root 在存放这两个文件的目录执行。其他架构或容器请沿用原来的构建方式。

```bash
(
  set -euo pipefail
  test "$(uname -s)" = Linux
  test "$(uname -m)" = x86_64
  sha256sum -c SHA256SUMS
  dir=/usr/local/XrayR
  test -f "$dir/XrayR"
  test ! -L "$dir/XrayR"
  backup=$(mktemp -d /root/XrayR-before-1.0.2.XXXXXXXX)
  printf '请记下备份路径 %s\n' "$backup"
  cp -p "$dir/XrayR" "$backup/XrayR"
  cp -p /etc/XrayR/config.yml "$backup/config.yml"
  unzip -p XrayR-linux-amd64.zip XrayR > "$backup/XrayR.new"
  chmod 0755 "$backup/XrayR.new"
  "$backup/XrayR.new" version | grep -F 'XrayR 1.0.2 '
  stage=$(mktemp "$dir/.XrayR.XXXXXXXX")
  install -m 0755 "$backup/XrayR.new" "$stage"
  mv -f "$stage" "$dir/XrayR"
)
```

确认校验成功并显示 1.0.2 后继续。该命令只替换磁盘上的主程序，不改菜单、服务文件或启动参数，也不自动检查进程或回退。**不要用压缩包中的模板覆盖原配置。** 手动重启前，正在运行的进程仍用旧版。若只升级程序，请在维护窗口执行 `systemctl restart XrayR.service` 并检查连接和上报。部分安装会监视配置变化，请在维护窗口内编辑配置。

## 1. 核对回源链路

先选一台低流量节点，备份现有配置、程序和 Cloudflare 规则。确认节点域名已开启 Cloudflare 代理，WSS 能直接回源到 XrayR，途中没有其他反向代理。此功能不能与 `EnableProxyProtocol: true` 或 REALITY 叠加。

**先验证回源 TLS，再设置令牌。** 为节点域名配置 [Full (strict)](https://developers.cloudflare.com/ssl/origin-configuration/ssl-modes/full-strict/)，确认证书有效、域名匹配，且没有规则将 HTTPS 请求改到明文 HTTP 或其他服务。不要向明文回源发送令牌。若同一站点还有其他服务，先评估更改加密模式的影响。

确认节点路径没有 Worker 改写访客地址，未启用移除访客 IP 的 `Remove visitor IP headers`。要保留真实 IPv6，避免使用 Pseudo IPv4 的 `Overwrite Headers` 模式。详见 [Cloudflare 请求头说明](https://developers.cloudflare.com/fundamentals/reference/http-request-headers/#cf-connecting-ip)。

## 2. 生成节点专用令牌和摘要

在可信、未录屏且未开启命令跟踪的本地终端执行。每个节点单独生成一次。

```bash
(
  set -e
  token=$(openssl rand -hex 32)
  printf 'Cloudflare 令牌  %s\n' "$token"
  printf 'XrayR 摘要       '
  printf '%s' "$token" | openssl dgst -sha256 | awk '{print $NF}'
)
```

两行各有 64 个十六进制字符。第一行是 Cloudflare 使用的原始令牌，第二行是对令牌文本直接计算的 SHA-256 摘要，不含尾部换行。不要把令牌写进节点配置、客户端、日志或工单。限制能查看规则的人员，令牌泄露时重新生成并同步更新两端。

## 3. 限定 Cloudflare 请求头规则

在对应站点进入 **Rules → Overview → Create rule → Request Header Transform Rule**，选择自定义匹配条件。将示例域名和路径替换为实际节点的专用域名和握手路径。示例仅匹配客户端通过 HTTPS 443 发起的 WebSocket 升级请求。

```text
(ssl and cf.edge.server_port eq 443
 and http.host eq "node.example.com"
 and http.request.uri.path eq "/api/v1"
 and http.request.method eq "GET"
 and lower(http.request.headers["upgrade"][0]) eq "websocket")
```

选择 **Set static**，请求头名填写 `X-Origin-Verify`，值只粘贴第一行的原始令牌，覆盖同名请求头。检查后续规则不会删除或覆盖它，再部署。不要选择所有请求或添加响应头。若同一匹配条件还会路由到其他服务，请先隔离节点路由。

规则中的 [`ssl`](https://developers.cloudflare.com/ruleset-engine/rules-language/fields/reference/ssl/) 只检查客户端到 Cloudflare 的连接，回源加密依赖第 1 步。可核对官方[创建规则步骤](https://developers.cloudflare.com/rules/transform/request-header-modification/create-dashboard/)和[请求头字段](https://developers.cloudflare.com/ruleset-engine/rules-language/fields/reference/http.request.headers/)。

## 4. 启用节点并验证

编辑 `/etc/XrayR/config.yml`，在 `Nodes` 中找到对应节点，将以下字段合并到已有的 `ControllerConfig`。用第二行摘要替换占位符，保留原有端口、证书和其他字段。

```yaml
ControllerConfig:
  EnableProxyProtocol: false
  CloudflareOriginTokenSHA256: "替换为64位十六进制摘要"
```

先确认磁盘上的程序版本。重启会中断现有连接，请在低峰期逐台操作。systemd 安装可使用以下命令。

```bash
/usr/local/XrayR/XrayR version
sudo systemctl restart XrayR.service
sudo systemctl status XrayR.service --no-pager
```

使用已知公网出口的测试账号重新连接 WSS 并产生流量。等待 **90 秒加一个上报周期** 后检查该节点在线 IP、流量和限额表现。例如上报周期为 60 秒时，至少观察 150 秒。双入口还要单独验证 WS 80 可用，再推广到其他节点。公网 IP 数量不等于物理设备数量。

只有 TCP 对端属于程序内置的 [Cloudflare IPv4/IPv6 网段](https://www.cloudflare.com/ips/)、唯一的 `X-Origin-Verify` 与摘要匹配、且唯一的 `CF-Connecting-IP` 是有效公网地址时，WSS 才使用该地址。缺失、重复或校验失败时沿用 TCP 对端 IP，直连仍可按原有方式认证。若仍显示 Cloudflare 出口，按顺序检查匹配条件、令牌与摘要、访客 IP 请求头及回源路径。

## 回退

先停用该节点的请求头规则，再移除 `CloudflareOriginTokenSHA256` 或恢复备份配置，重启并复测。不要在令牌规则仍生效时切换到明文回源。

如需退回旧版，使用升级前自行保存的程序、配置和服务文件。离线升级可从命令输出的备份目录取回 `XrayR` 和 `config.yml`。恢复服务文件后执行 `systemctl daemon-reload`，再重启服务并核对日志、连接与上报。
