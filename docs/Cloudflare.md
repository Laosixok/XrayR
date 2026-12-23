# Cloudflare 直连 XrayR 的 WS / WSS 客户端 IP 识别

XrayR 1.0.3 新增明文 WS 握手签名验证，沿用 1.0.2 的 WSS 令牌验证。两项功能按节点独立启用，默认关闭。**升级本身不会开启 WS 真实 IP 上报。** 现有客户端、订阅和 SSPanel-Metron 面板无需改动。

| 现有入口 | 需要的配置 |
| --- | --- |
| 直连，不经过 Cloudflare | 保留现有配置 |
| [明文 WS](#ws-配置) | Cloudflare Worker 签名，XrayR 填 `CloudflareWSPublicKey` |
| [WSS](#wss-配置) | HTTPS 严格回源，请求头规则和 `CloudflareOriginTokenSHA256` |
| [VLESS 双入口](SSPanel-Metron.md) | 保留 `WSAdditionalTLSPort` 和证书，在同一个 `ControllerConfig` 下分别添加需要的字段 |

先选一个低流量节点，备份程序、配置、证书、服务文件和 Cloudflare 规则。确认 DNS 为已代理（橙色云），Cloudflare 直接回源到 XrayR，途中没有其他反向代理。请勿与 `EnableProxyProtocol: true` 或 REALITY 一起使用。关闭该路径上的访客 IP 移除与改写功能，特别是 `Remove visitor IP headers` 和 Pseudo IPv4 的 `Overwrite Headers`。[Cloudflare 请求头说明](https://developers.cloudflare.com/fundamentals/reference/http-headers/#cf-connecting-ip)

**端口可自定义。** 客户端连接 Cloudflare 的端口要在 [Cloudflare 代理端口列表](https://developers.cloudflare.com/fundamentals/reference/network-ports/)内，HTTP 支持 80、2082 等。XrayR 的 WS 监听端口沿用面板下发值，WSS 第二端口沿用原配置（示例为 443，历史默认模板为 8443）。若有端口映射，请确认实际回源端口对应正确的监听入口，保持原始 Host 和路径。

## 一键升级到 1.0.3

已运行 1.0.3 的节点直接进入 [WS 配置](#ws-配置)或 [WSS 配置](#wss-配置)。Linux x86_64 / systemd 标准安装（`/usr/local/XrayR/XrayR`）可选用下面的在线命令或[本地升级包](#使用本地升级包)。容器、其他架构和自定义程序路径请沿用原部署方式。

使用 root 在可信目录执行。安装脚本和程序均固定为 [1.0.3](https://github.com/Laosixok/XrayR/releases/tag/1.0.3)，无需卸载旧版。

```bash
curl -fsSL https://raw.githubusercontent.com/Laosixok/XrayR/1.0.3/install.sh -o install-1.0.3.sh && test -s install-1.0.3.sh && bash install-1.0.3.sh --version 1.0.3
```

脚本保留已有目录权限、配置、证书和路由。运行中的服务默认重启并接受 10 秒启动检查，失败时尝试恢复旧程序和原启动参数。成功后清理临时副本。检查服务状态无法确认实际连接和上报是否正常。

如需延后重启，在命令末尾加 `--no-restart`。旧进程会继续运行，原先停止的服务也会保持停止。手动重启不会触发安装脚本的启动检查和回退。使用新版菜单也可执行 `xrayr update 1.0.3 --no-restart`，该方式从 master 获取安装脚本。

## 使用本地升级包

下载同一版本的 [XrayR-linux-amd64.zip](https://github.com/Laosixok/XrayR/releases/download/1.0.3/XrayR-linux-amd64.zip) 和 [SHA256SUMS](https://github.com/Laosixok/XrayR/releases/download/1.0.3/SHA256SUMS)，放在同一可信目录。离线主机先备齐 Bash、unzip、sha256sum 和安装依赖。使用 root 进入该目录执行。以下命令先校验 ZIP，再从中提取并运行安装脚本，另存旧程序、标准配置和服务文件供手动回退。

```bash
(
  set -euo pipefail
  test "$(uname -s)" = Linux
  test "$(uname -m)" = x86_64
  download=$PWD
  grep -Eq '^[[:xdigit:]]{64} [ *]XrayR-linux-amd64\.zip$' SHA256SUMS
  sha256sum -c SHA256SUMS
  dir=/usr/local/XrayR
  test -f "$dir/XrayR"
  test ! -L "$dir/XrayR"
  backup=$(mktemp -d /root/XrayR-before-1.0.3.XXXXXXXX)
  printf '请记下备份路径 %s\n' "$backup"
  cp -p "$dir/XrayR" "$backup/XrayR"
  cp -p /etc/XrayR/config.yml "$backup/config.yml"
  cp -p /etc/systemd/system/XrayR.service "$backup/XrayR.service"
  unzip -q XrayR-linux-amd64.zip install.sh -d "$backup"
  cd "$backup"
  bash ./install.sh --version 1.0.3 --local-dir "$download"
)
```

确认显示 `XrayR-linux-amd64.zip: OK` 和安装完成后继续。如果已在空目录解压校验过的同一版发行包，可在解压目录执行 `bash ./install.sh --version 1.0.3 --local-dir /path/to/download`，将路径替换为**同时存放 ZIP 和 SHA256SUMS 的目录**。本地升级也会更新管理菜单，默认重启运行中的服务，可追加 `--no-restart`。**不要用压缩包中的模板覆盖原配置。** 部分安装会监视配置变化，请在维护窗口内编辑配置。

## WS 配置

适用于客户端以 WS 连接 Cloudflare、Cloudflare 以 HTTP 直接回源到 XrayR 的节点。Worker 使用 `CF-Connecting-IP`，为匹配的握手请求添加 `X-XrayR-WS-Proof` 签名。无需手动添加或修改访客 IP 请求头，节点不会使用 `X-Forwarded-For` 识别客户端。**签名用于核对地址，WS 仍是明文传输。** 不要在 HTTP 上发送 WSS 令牌或使用静态头替代签名。

### 1. 在本机准备脚本和密钥

下面两个文件固定为 1.0.3。已有源码或已校验并解压发行包时，可以直接使用 `release/cloudflare/` 目录下的同名文件。

| 文件 | 用途 |
| --- | --- |
| [generate-key.mjs](https://github.com/Laosixok/XrayR/blob/1.0.3/release/cloudflare/generate-key.mjs) | 在可信本机运行，生成密钥对 |
| [ws-worker.mjs](https://raw.githubusercontent.com/Laosixok/XrayR/1.0.3/release/cloudflare/ws-worker.mjs) | 将此文件全文粘贴到 Cloudflare 的代码编辑器 |

在未录屏、未记录会话的本地终端，用 Node.js 20 或更新版本执行。服务器无需安装 Node.js。已有文件时，在源码或发行包根目录只执行最后一行。首次下载时，在可信空目录执行整段。

```bash
mkdir -p release/cloudflare && \
curl -fsSL https://raw.githubusercontent.com/Laosixok/XrayR/1.0.3/release/cloudflare/generate-key.mjs -o release/cloudflare/generate-key.mjs && \
node release/cloudflare/generate-key.mjs
```

每次运行都会生成新的一对密钥。**每个 Worker 只需生成一次，两个值取自同一次输出。** 只复制每行名称后面的值，不带名称、空格或引号。

- 第一行 `XRAYR_WS_PRIVATE_KEY` 是 Ed25519 私钥（PKCS#8 DER，Base64 编码），只填入 Worker 的 Secret。不要把私钥写入 Worker 源码、节点配置、日志、工单或聊天。
- 第二行 `CloudflareWSPublicKey` 是节点使用的 64 位十六进制公钥。

### 2. 创建空白 Worker 并部署脚本

1. 登录 [Cloudflare 控制台](https://dash.cloudflare.com/)，进入节点所属账户，选择 **Workers & Pages → Create application → Start with Hello World!**。如出现 **Get started**，点击继续。
2. 起一个便于识别的名称，例如 `xrayr-ws-ip`，选择 **Deploy**。此时只创建了空白 Worker，暂不绑定域名或路由。[创建步骤](https://developers.cloudflare.com/workers/get-started/dashboard/)
3. 打开该 Worker，点击 **Edit code**，清空编辑器中的 Hello World 示例。将 [ws-worker.mjs 原文](https://raw.githubusercontent.com/Laosixok/XrayR/1.0.3/release/cloudflare/ws-worker.mjs)从第一行到最后一行完整粘贴，点击 **Deploy** 并确认。脚本本身不需要改域名或填入私钥。
4. 确认 Worker [兼容日期](https://developers.cloudflare.com/workers/configuration/compatibility-flags/)不早于 2024-09-02，未开启 `ignore_custom_ports` 或 `global_fetch_strictly_public`。前者可能忽略自定义端口，后者可能使同站点请求再次触发 Worker。

### 3. 配置私钥和允许签名的端点

在该 Worker 内打开 **Settings → Variables and Secrets → Add**。添加第一项后点击 **Add variable** 添加第二项，再点击 **Deploy**。[变量设置说明](https://developers.cloudflare.com/workers/configuration/environment-variables/#add-environment-variables-via-the-dashboard) · [Secret 设置说明](https://developers.cloudflare.com/workers/configuration/secrets/#via-the-dashboard)

| Variable name | Type | Value |
| --- | --- | --- |
| `XRAYR_WS_PRIVATE_KEY` | **Secret** | 第 1 步第一行的私钥值 |
| `XRAYR_WS_ENDPOINTS` | **Text** | 先填一个节点，例如 `http://node.example.com/api/v1` |

把 `node.example.com` 和 `/api/v1` 换成客户端实际连接 Cloudflare 时使用的域名和 WS 路径。按 HTTP 握手 URL 填写，保留 `http://`，去掉 `?ed=256` 等查询参数。路径区分大小写和末尾斜杠，端点值不加通配符。

**使用 2082 时**，若客户端连接 Cloudflare 的端口为 2082，在域名和路径之间插入 `:2082`，即把上面的域名部分换成 `node.example.com:2082`，保留原路径。若客户端走 80、仅源站监听 2082，端点仍省略端口。确认 WAF 允许实际使用的端口。

### 4. 绑定 HTTP 路由

1. 检查已有路由、重定向及 WAF 规则。确认该域名的 WS 路径能以 HTTP 访问，不会被强制重定向到 HTTPS。
2. 打开 **Settings → Domains & Routes → Add → Route**，在 **Zone** 选择现有节点域名所属站点。已有橙色云 DNS 记录保持原样，无需新增 Custom Domain 或替换客户端域名。
3. 在 **Route** 填写 `http://node.example.com/api/v1*`，换成自己的域名和路径，点击 **Add route**。使用 2082 时这里仍按域名和路径填写，具体端口由第 3 步的端点限定。保留 `http://` 以免匹配 WSS。结尾的 `*` 允许附带查询参数，只有端点列表内精确匹配的路径才签名。保持同站点直接回源，避免跨站点 Worker 转发。[路由说明](https://developers.cloudflare.com/workers/configuration/routing/routes/)

**多个节点共用一个 Worker** 时，先试通一个节点再扩展。每个端点用英文逗号隔开，填在同一个 `XRAYR_WS_ENDPOINTS` 文本框中。例如两个域名、三个路径可以填写以下单行内容。

```text
http://node.example.com/api/v1,http://node.example.com/ws,http://node2.example.com/connect
```

依次添加 `http://node.example.com/api/v1*`、`http://node.example.com/ws*` 和 `http://node2.example.com/connect*` 三条 Route。同一域名和路径同时使用 80、2082 时，在端点列表中写两项，第二项在域名后加 `:2082`。共用 Worker 的节点都使用同一公钥。需要独立轮换时可分别部署。

关注 [Workers 请求额度](https://developers.cloudflare.com/workers/platform/limits/#daily-requests)。超额时，路由的 Fail open 模式会绕过 Worker，客户端 IP 识别会退回 TCP 对端地址，可能影响在线数和设备限制。Fail closed 模式会中断新连接。

### 5. 在节点启用 WS 识别

在 `/etc/XrayR/config.yml` 的 `Nodes` 中按 `ApiConfig.NodeID` 找到对应节点，将第 1 步第二行的公钥值填入已有的 `ControllerConfig`。新字段与 `ListenIP` 同级。保留其他设置，请勿重复创建 `ControllerConfig`。

```yaml
ControllerConfig:
  CloudflareWSPublicKey: "替换为第二行的64位十六进制公钥"
```

启用系统时钟同步，节点与 Worker 的时间差不得超过 30 秒。只启用 WS 或已配置 WSS 时，直接进入[验证](#验证)。原有 WSS 规则和 `CloudflareOriginTokenSHA256` 保持不变。要同时新增 WSS 验证，可完成下一节再重启。

## WSS 配置

已有 1.0.2 WSS 验证配置可继续使用。仅启用 WSS 无需部署 Worker。

### 1. 核对 HTTPS 回源

**先验证回源 TLS，再设置令牌。** 为节点域名配置 [Full (strict)](https://developers.cloudflare.com/ssl/origin-configuration/ssl-modes/full-strict/)，确认证书有效、域名匹配，且没有规则将 HTTPS 请求改到明文 HTTP 或其他服务。不要向明文回源发送令牌。若同一站点还有其他服务，先评估更改加密模式的影响。

### 2. 生成节点专用令牌和摘要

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

### 3. 限定 Cloudflare 请求头规则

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

### 4. 启用 WSS 识别

编辑 `/etc/XrayR/config.yml`，在 `Nodes` 中找到对应节点，将以下字段合并到已有的 `ControllerConfig`。用第二行摘要替换占位符，保留原有端口、证书和其他字段。

```yaml
ControllerConfig:
  EnableProxyProtocol: false
  CloudflareOriginTokenSHA256: "替换为64位十六进制摘要"
```

## 验证

先确认磁盘上的程序版本。重启会中断现有连接，请在低峰期逐台操作。systemd 安装可使用以下命令。

```bash
/usr/local/XrayR/XrayR version
sudo systemctl restart XrayR.service
sudo systemctl status XrayR.service --no-pager
sudo journalctl -u XrayR.service -n 40 --no-pager
```

**等首批用户同步完成后再试连。** 端口开始监听时，面板用户列表可能尚未加载。可核对日志中的 `Added … new users` 或面板的用户同步状态。若刚启动时连接被拒绝，等待同步完成后再重试。若持续失败，请检查面板接口和用户状态。不要公开包含用户信息或密钥的日志。

1. 用已知公网出口的同一测试账号重新连接节点，在各入口产生上下行流量。双入口分别测试 WS、WSS。使用 2082 时，单独测试客户端实际使用的端口。
2. 测试 WS 后打开 **Workers & Pages → 该 Worker → Metrics**，检查请求数和错误。单独打开 `workers.dev` 预览页无法验证节点握手，调用数增加也不能证明节点已接受签名。[指标说明](https://developers.cloudflare.com/workers/observability/metrics-and-analytics/)
3. 等待面板原有在线记录过期并再观察一个上报周期（例如在线窗口 90 秒、上报周期 60 秒时至少等待 150 秒）。在面板核对该账号的在线 IP 是否为已知公网出口、流量增量及设备限额是否符合预期。两端均启用识别时，同一个公网 IP 应只计一次。不同公网 IP（包括 IPv4 和 IPv6）仍可能分别计数。复测直连节点后再逐台推广。

节点仅对来自内置 [Cloudflare 网段](https://www.cloudflare.com/ips/)且访客地址有效的连接进行识别。WS 校验握手时间、域名与端口、路径、地址及签名。每个监听入口在内存中记录已验证的随机数，重复或缓存已满时沿用 TCP 对端 IP。WSS 验证 `X-Origin-Verify`。验证失败时也沿用 TCP 对端 IP，所有连接仍需通过原有用户认证。若仍显示 Cloudflare 出口，先查地址头与回源链路，再按入口核对。

- **WS** 核对 Worker 路由是否命中、端点是否含正确的入口端口和路径、私钥与公钥是否配对、时钟和额度是否正常。不要打印请求头或密钥。
- **WSS** 核对 HTTPS 回源、请求头规则、令牌和摘要，确认没有其他规则覆盖请求头。

## 回退

- **WS** 在 **Settings → Domains & Routes** 移除该节点专用的路由，在 `XRAYR_WS_ENDPOINTS` 中删除对应端点并重新部署，再移除节点的 `CloudflareWSPublicKey`，重启并复测。若同一路由仍覆盖其他端口，保留该路由，只移除对应端点。不要删除其他节点在用的 Worker 或私钥。
- **WSS** 先停用该节点的请求头规则，再移除 `CloudflareOriginTokenSHA256`，重启并复测。不要在令牌规则仍生效时切换到明文回源。

如需退回旧版，使用升级前自行保存的程序、配置和服务文件。按本地升级命令操作的用户可从命令输出的备份目录取回 `XrayR`、`config.yml` 和 `XrayR.service`。在维护窗口停止服务并恢复原文件和权限，执行 `systemctl daemon-reload`，再启动服务并核对用户同步、日志、连接与上报。
