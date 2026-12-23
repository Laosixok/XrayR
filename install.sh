#!/usr/bin/env bash
# Install or upgrade the binaries published by Laosixok/XrayR.
set -euo pipefail

repo="Laosixok/XrayR"
install_dir="/usr/local/XrayR"
config_dir="/etc/XrayR"
unit_dir="/etc/systemd/system"
bin_link="/usr/local/bin/XrayR"
legacy_bin_dir="/usr/bin"
version="latest"
local_dir=""
template="default"
restart_running=1
work_dir=""
stage_dir=""
rollback_pending=0
restart_attempted=0
menu_only=0

fail() { printf '错误：%s\n' "$*" >&2; exit 1; }
info() { printf '%s\n' "$*"; }
usage() {
    cat <<'HELP'
用法：bash install.sh [--version 1.0.3] [--local-dir 目录] [--template default|ws-tls|protocols] [--no-restart]
默认下载本仓库最新 Release。重复运行用于升级。
保留现有配置和证书，兼容旧服务的 -config 参数。首次安装设置开机自启，不立即启动。
运行中的服务重启失败时尝试恢复旧程序和启动参数。成功后不保留升级副本。
--menu-only 只安装或修复管理菜单，不重新下载主程序。
--local-dir 从指定目录读取 ZIP 和 SHA256SUMS，不联网。请同时指定 --version。
--template 只决定首次创建的配置模板；不会替换现有 config.yml。
--no-restart 升级后不重启已运行的服务。
HELP
}

parse_args() {
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --version) [[ $# -ge 2 ]] || fail '--version 缺少版本号'; version="$2"; shift 2 ;;
            --local-dir)
                [[ $# -ge 2 && -n "${2:-}" && -d "${2:-}" ]] || fail '--local-dir 需要一个已存在的目录'
                local_dir="$2"
                shift 2 ;;
            --template) [[ $# -ge 2 ]] || fail '--template 缺少模板名'; template="$2"; shift 2 ;;
            --menu-only) menu_only=1; shift ;;
            --no-restart) restart_running=0; shift ;;
            -h|--help) usage; exit 0 ;;
            *) fail "未知参数：$1" ;;
        esac
    done
    [[ "$version" =~ ^[a-zA-Z0-9][a-zA-Z0-9._-]*$ ]] || fail '版本号格式无效'
    if [[ -n "$local_dir" ]]; then
        [[ "$version" != latest ]] || fail '本地安装请使用 --version 指定版本号'
        [[ "$menu_only" == 0 ]] || fail '--local-dir 不能与 --menu-only 同时使用'
    fi
    case "$template" in default|ws-tls|protocols) ;; *) fail '模板仅支持 default、ws-tls 或 protocols' ;; esac
}

require_host() {
    [[ "$(uname -s)" == Linux ]] || fail '仅支持 Linux systemd 主机'
    [[ "$(id -u)" == 0 ]] || fail '请使用 root 或 sudo bash install.sh'
    case "$(uname -m)" in
        x86_64|amd64) asset="XrayR-linux-amd64.zip" ;;
        *) fail '当前发行版仅提供 Linux amd64 程序；其他架构请从源码构建' ;;
    esac
    command -v systemctl >/dev/null 2>&1 || fail '需要已运行 systemd 的主机；容器请使用 Docker 部署方式'
    systemctl --version >/dev/null || fail 'systemd 不可用；容器请使用 Docker 部署方式'
    ensure_dependencies
}

has_ca_bundle() {
    [[ -s /etc/ssl/certs/ca-certificates.crt || -s /etc/pki/tls/certs/ca-bundle.crt ]]
}

ensure_dependencies() {
    local cmd package need_cert=1
    local packages=()
    if [[ -n "$local_dir" ]]; then
        # No downloads or package-manager operations in local mode.
        for cmd in unzip sha256sum awk install mktemp sed cp df grep mv ln head readlink; do
            command -v "$cmd" >/dev/null 2>&1 || fail "本地升级缺少 $cmd，请预先安装"
        done
        return 0
    fi
    for cmd in curl unzip sha256sum awk install mktemp sed cp df du; do
        if ! command -v "$cmd" >/dev/null 2>&1; then
            case "$cmd" in
                curl|unzip) package="$cmd" ;;
                awk) package=gawk ;;
                sed) package=sed ;;
                *) package=coreutils ;;
            esac
            if [[ " ${packages[*]-} " != *" $package "* ]]; then packages+=("$package"); fi
        fi
    done
    if has_ca_bundle; then need_cert=0; fi
    [[ "$need_cert" == 0 ]] || packages+=(ca-certificates)
    if [[ -n "${packages[*]-}" ]]; then
        info "自动安装基础依赖：${packages[*]}"
        if command -v apt-get >/dev/null 2>&1; then
            apt-get update || fail '软件源更新失败，请检查网络和磁盘空间'
            DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends "${packages[@]}" || fail '依赖安装失败，请检查软件源、磁盘空间或包管理器锁'
        elif command -v dnf >/dev/null 2>&1; then
            dnf install -y "${packages[@]}" || fail '依赖安装失败，请检查软件源或磁盘空间'
        elif command -v yum >/dev/null 2>&1; then
            yum install -y "${packages[@]}" || fail '依赖安装失败，请检查软件源或磁盘空间'
        else
            fail "未找到支持的包管理器（apt-get/dnf/yum），请手动安装：${packages[*]}"
        fi
    fi
    for cmd in curl unzip sha256sum awk install mktemp sed cp df du; do
        command -v "$cmd" >/dev/null 2>&1 || fail "安装依赖后仍缺少 $cmd"
    done
    has_ca_bundle || fail '未找到系统 CA 证书包，请检查 ca-certificates 安装'
}

check_install_space() {
    local target="$install_dir" temporary="${TMPDIR:-/tmp}" target_free temp_free target_device temp_device
    local target_need=262144 temp_need=262144
    while [[ ! -d "$target" ]]; do target=$(dirname "$target"); done
    [[ -d "$temporary" ]] || fail '临时目录不存在，请检查 TMPDIR'
    target_free=$(df -Pk "$target" | awk 'END {print $4}')
    temp_free=$(df -Pk "$temporary" | awk 'END {print $4}')
    target_device=$(df -Pk "$target" | awk 'END {print $1}')
    temp_device=$(df -Pk "$temporary" | awk 'END {print $1}')
    [[ "$target_free" =~ ^[0-9]+$ && "$temp_free" =~ ^[0-9]+$ ]] || fail '无法确定磁盘可用空间'
    if [[ "$target_device" == "$temp_device" ]]; then
        target_need=$((target_need + temp_need))
        [[ "$target_free" -ge "$target_need" ]] || fail "磁盘空间不足：下载、解压和安装预计至少需要 $((target_need / 1024 + 1)) MB，可用 $((target_free / 1024)) MB。请清理空间后重试；未替换现有程序。"
    else
        [[ "$temp_free" -ge "$temp_need" ]] || fail '临时目录可用空间不足 256 MB，请清理或设置 TMPDIR'
        [[ "$target_free" -ge "$target_need" ]] || fail "安装目录空间不足，至少需要 $((target_need / 1024 + 1)) MB；未替换现有程序。"
    fi
}

resolve_version() {
    if [[ "$version" == latest ]]; then
        local resolved
        resolved=$(curl -fsSL --retry 3 -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest")
        version="${resolved##*/}"
    fi
    [[ "$version" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+([._-][a-zA-Z0-9._-]+)?$ ]] || fail '无法解析发行版本，请使用 --version 指定版本'
}

verify_archive() {
    local expected actual name
    expected=$(awk -v name="$asset" '$2 == name || $2 == "*" name {print $1}' "$work_dir/SHA256SUMS")
    [[ "$expected" =~ ^[a-fA-F0-9]{64}$ ]] || fail '校验文件中没有唯一有效的程序摘要'
    actual=$(sha256sum "$work_dir/$asset" | awk '{print $1}')
    [[ "$actual" == "$expected" ]] || fail '程序校验失败，未修改现有安装'
    while IFS= read -r name; do
        case "$name" in /*|*\\*|..|../*|*/../*|*/..) fail '压缩包包含不安全路径' ;; esac
    done < <(unzip -Z1 "$work_dir/$asset")
}

ensure_dir() {
    [[ -d "$2" ]] || install -d -m "$1" "$2"
}

# A temporary hard link keeps the previous executable available until the
# service passes its startup checks. No credentials or user files are copied.
finish_install() {
    local status=$?
    trap - EXIT
    set +e
    if [[ "$rollback_pending" == 1 ]]; then
        status=1
        if ! mv -f "$stage_dir/previous" "$install_dir/XrayR"; then
            echo "旧程序恢复失败，保留恢复目录 $stage_dir" >&2
            stage_dir=""
        elif [[ -f "$stage_dir/old-unit" ]] && ! cat "$stage_dir/old-unit" > "$unit_dir/XrayR.service"; then
            echo "服务文件恢复失败，保留恢复目录 $stage_dir" >&2
            stage_dir=""
        elif ! systemctl daemon-reload; then
            echo '旧程序已恢复，systemd 重新加载失败，请检查服务。' >&2
        elif [[ "$restart_attempted" == 1 ]] && { ! systemctl restart XrayR.service || ! wait_service; }; then
            echo '旧程序已恢复，服务未通过启动检查，请检查 journalctl -u XrayR.service。' >&2
        else
            echo '已回退到旧程序和原有启动参数。' >&2
        fi
    fi
    [[ -z "$stage_dir" ]] || rm -rf -- "$stage_dir"
    [[ -z "$work_dir" ]] || rm -rf -- "$work_dir"
    exit "$status"
}

install_release() {
    local was_running=0 file candidate first_install=1 reported unit="$unit_dir/XrayR.service"
    check_install_space
    work_dir=$(mktemp -d)
    trap finish_install EXIT
    local base="https://github.com/$repo/releases/download/$version"
    if [[ -n "$local_dir" ]]; then
        info "读取 XrayR $version 本地包 ($asset)…"
        for file in "$asset" SHA256SUMS; do
            [[ -f "$local_dir/$file" && -s "$local_dir/$file" ]] || fail "本地目录缺少有效的 $file"
            cp -- "$local_dir/$file" "$work_dir/$file"
        done
    else
        info "下载 XrayR $version ($asset)…"
        curl -fsSL --retry 3 "$base/$asset" -o "$work_dir/$asset"
        curl -fsSL --retry 3 "$base/SHA256SUMS" -o "$work_dir/SHA256SUMS"
    fi
    verify_archive
    mkdir "$work_dir/unpacked"
    unzip -oq "$work_dir/$asset" -d "$work_dir/unpacked" </dev/null || fail '解压失败，请检查磁盘空间；未替换现有程序'
    [[ -f "$work_dir/unpacked/XrayR" && ! -L "$work_dir/unpacked/XrayR" ]] || fail '发行包缺少常规程序文件'
    if [[ -s "$work_dir/unpacked/XrayR.sh" && -f "$work_dir/unpacked/XrayR.sh" && ! -L "$work_dir/unpacked/XrayR.sh" ]]; then
        cp "$work_dir/unpacked/XrayR.sh" "$work_dir/manager.sh"
        bash -n "$work_dir/manager.sh" || fail '包内管理脚本语法检查失败'
    else
        [[ -z "$local_dir" ]] || fail '本地发行包缺少管理脚本 XrayR.sh'
        download_manager
    fi
    case "$template" in
        default) candidate="config_sspanel_metron_default.yml.example" ;;
        ws-tls) candidate="config_sspanel_metron_ws_tls.yml.example" ;;
        protocols) candidate="config_sspanel_metron_protocols.yml.example" ;;
    esac
    if [[ -z "$local_dir" && "$template" == default && ! -f "$work_dir/unpacked/$candidate" && ! -e "$config_dir/config.yml" ]]; then
        curl -fsSL --retry 3 "https://raw.githubusercontent.com/$repo/master/release/config/$candidate" -o "$work_dir/unpacked/$candidate"
    fi
    [[ -e "$config_dir/config.yml" || -f "$work_dir/unpacked/$candidate" ]] || fail '发行包缺少所选配置模板'
    ensure_dir 0755 "$install_dir"
    if command -v flock >/dev/null 2>&1; then
        # Check the current service state under the same lock as the replacement.
        exec 9<"$install_dir"
        flock -n 9 || fail '无法获取升级锁，请检查是否已有安装任务。未替换现有程序'
    fi
    if [[ -e "$install_dir/XrayR" || -e "$unit" ]]; then first_install=0; fi
    [[ ! -L "$config_dir/config.yml" || -f "$config_dir/config.yml" ]] || fail '现有配置链接不可用，请先检查链接目标'
    [[ ! -L "$install_dir/XrayR" ]] || fail '主程序为自定义符号链接，请按原部署方式升级'
    [[ ! -L "$unit" || -f "$unit" ]] || fail '服务已屏蔽或链接不可用，未替换程序'
    if systemctl is-active --quiet XrayR.service; then was_running=1; fi
    if [[ "$was_running" == 1 && ! -f "$install_dir/XrayR" ]]; then
        fail '服务正在其他路径运行，请按原部署方式升级'
    fi
    stage_dir=$(mktemp -d "$install_dir/.upgrade.XXXXXXXX")
    install -m 0755 "$work_dir/unpacked/XrayR" "$stage_dir/XrayR"
    reported=$("$stage_dir/XrayR" version) || fail '新程序无法运行，未替换现有程序'
    [[ "$reported " == "XrayR ${version#v} "* ]] || fail '包内程序版本与指定版本不符，未替换现有程序'
    ensure_dir 0755 "$unit_dir"
    ensure_dir 0700 "$config_dir"
    if [[ ! -e "$config_dir/config.yml" && ! -f "$unit" ]]; then
        install -m 0600 "$work_dir/unpacked/$candidate" "$config_dir/config.yml"
    fi
    for file in dns.json route.json custom_inbound.json custom_outbound.json rulelist geoip.dat geosite.dat; do
        if [[ ! -e "$config_dir/$file" && ! -L "$config_dir/$file" && -f "$work_dir/unpacked/$file" ]]; then
            install -m 0600 "$work_dir/unpacked/$file" "$config_dir/$file"
        fi
    done
    for file in LICENSE NOTICE.md THIRD_PARTY_NOTICES.md; do
        [[ ! -f "$work_dir/unpacked/$file" ]] || install -m 0644 "$work_dir/unpacked/$file" "$install_dir/$file"
    done
    if [[ ! -e "$unit_dir/XrayR.service" ]]; then
        cat > "$unit_dir/XrayR.service" <<UNIT
[Unit]
Description=XrayR backend for SSPanel-Metron
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
WorkingDirectory=$config_dir
ExecStart=$install_dir/XrayR --config $config_dir/config.yml
Restart=on-failure
RestartSec=5s
LimitNOFILE=1048576

[Install]
WantedBy=multi-user.target
UNIT
    fi
    # Preserve paths, user, restart policy and all arguments except legacy -config.
    if grep -q '^[[:space:]]*ExecStart[[:space:]]*=.*[[:space:]]-config[[:space:]=]' "$unit"; then
        cp "$unit" "$stage_dir/old-unit"
        sed '/^[[:space:]]*ExecStart[[:space:]]*=/s/\([[:space:]]\)-config\([[:space:]=]\)/\1--config\2/g' "$unit" > "$stage_dir/new-unit"
    fi
    if [[ -f "$install_dir/XrayR" ]]; then
        ln "$install_dir/XrayR" "$stage_dir/previous"
    fi
    mv -f "$stage_dir/XrayR" "$install_dir/XrayR"
    if [[ -f "$stage_dir/previous" ]]; then rollback_pending=1; fi
    if [[ -f "$stage_dir/new-unit" ]]; then
        cat "$stage_dir/new-unit" > "$unit"
        info '已兼容旧服务启动参数 -config → --config。'
    fi
    systemctl daemon-reload
    if [[ "$first_install" == 1 ]]; then
        systemctl enable XrayR.service
        info '已设置 XrayR 开机自启；填写配置后再手动启动。'
    fi
    if [[ "$was_running" == 1 && "$restart_running" == 1 ]]; then
        restart_attempted=1
        if ! systemctl restart XrayR.service || ! wait_service; then
            fail '新版本启动检查失败，正在尝试回退。'
        fi
        info '已重启 XrayR，服务通过 10 秒启动检查。'
        info '请等待用户同步完成，再核对客户端连接、在线 IP 和流量。'
    elif [[ "$was_running" == 1 ]]; then
        info '已暂缓重启。当前进程仍在运行旧版，请择时执行 systemctl restart XrayR.service。'
    elif [[ "$first_install" == 0 ]]; then
        info '服务保持停止状态。'
    fi
    rollback_pending=0
    install_manager
    info "XrayR $version 安装完成。现有配置和证书保持不变。"
    if [[ -f "$work_dir/unpacked/Cloudflare.md" ]]; then
        info "Cloudflare 真实 IP 识别沿用现有配置。部署说明 https://github.com/$repo/blob/$version/docs/Cloudflare.md"
    fi
    if [[ "$first_install" == 1 ]]; then
        info "填写 $config_dir/config.yml 后执行 systemctl start XrayR.service"
    fi
    info '使用 journalctl -u XrayR.service -f 查看日志。'
}

wait_service() {
    # systemctl restart can succeed before a Type=simple process exits.
    local check current pid=""
    for check in 1 2 3 4 5; do
        sleep 2
        systemctl is-active --quiet XrayR.service || return 1
        current=$(systemctl show -p MainPID --value XrayR.service 2>/dev/null || true)
        if [[ "$current" =~ ^[0-9]+$ ]]; then
            [[ "$current" != 0 && ( -z "$pid" || "$pid" == "$current" ) ]] || return 1
            pid=$current
        fi
    done
}

download_manager() {
    curl -fsSL --retry 3 "https://raw.githubusercontent.com/$repo/master/XrayR.sh" -o "$work_dir/manager.sh"
    [[ -s "$work_dir/manager.sh" ]] && bash -n "$work_dir/manager.sh" || fail '管理脚本为空或语法检查失败'
}
install_manager() {
    ensure_dir 0755 "$install_dir"
    ensure_dir 0755 "$(dirname "$bin_link")"
    install -m 0755 "$work_dir/manager.sh" "$install_dir/manager.sh.new"
    mv -f "$install_dir/manager.sh.new" "$install_dir/manager.sh"
    ln -sfn "$install_dir/manager.sh" "$bin_link"
    ln -sfn "$install_dir/manager.sh" "$(dirname "$bin_link")/xrayr"
    # Only replace known legacy menu links or scripts, never a standalone binary.
    local name path
    for name in XrayR xrayr; do
        path="$legacy_bin_dir/$name"
        if [[ -L "$path" && ( "$(readlink "$path")" == "$legacy_bin_dir/XrayR" || "$(readlink "$path")" == "$install_dir/manager.sh" ) ]] ||
           { [[ -f "$path" && ! -L "$path" ]] && [[ "$(head -c 2 "$path")" == '#!' ]] && grep -q 'XrayR' "$path"; }; then
            ln -sfn "$install_dir/manager.sh" "$path"
        fi
    done
    info '管理菜单已安装，执行 xrayr 或 XrayR 打开。'
}
main() {
    parse_args "$@"; require_host
    if [[ "$menu_only" == 1 ]]; then
        [[ -x "$install_dir/XrayR" ]] || fail '未找到已安装的主程序，请先正常安装'
        work_dir=$(mktemp -d)
        trap '[[ -z "$work_dir" ]] || rm -rf -- "$work_dir"' EXIT
        download_manager; install_manager
    else resolve_version; install_release; fi
}
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then main "$@"; fi
