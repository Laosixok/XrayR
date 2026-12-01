#!/usr/bin/env bash
# Install or upgrade the binaries published by Laosixok/XrayR.
set -euo pipefail

repo="Laosixok/XrayR"
install_dir="/usr/local/XrayR"
config_dir="/etc/XrayR"
unit_dir="/etc/systemd/system"
bin_link="/usr/local/bin/XrayR"
legacy_bin_dir="/usr/bin"
backup_dir=""
version="latest"
template="default"
restart_running=1
work_dir=""
menu_only=0

fail() { printf '错误：%s\n' "$*" >&2; exit 1; }
info() { printf '%s\n' "$*"; }
usage() {
    cat <<'HELP'
用法：bash install.sh [--version 1.0.1] [--template default|ws-tls|protocols] [--no-restart]
默认下载本仓库最新 Release；重复运行用于升级。
现有配置、证书保留；旧服务的 -config 参数自动兼容为 --config。首次安装不自动启动。
--menu-only 只安装或修复管理菜单，不重新下载主程序。
--template 只决定首次创建的配置模板；不会替换现有 config.yml。
--no-restart 升级后不重启已运行的服务。
HELP
}

parse_args() {
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --version) [[ $# -ge 2 ]] || fail '--version 缺少版本号'; version="$2"; shift 2 ;;
            --template) [[ $# -ge 2 ]] || fail '--template 缺少模板名'; template="$2"; shift 2 ;;
            --menu-only) menu_only=1; shift ;;
            --no-restart) restart_running=0; shift ;;
            -h|--help) usage; exit 0 ;;
            *) fail "未知参数：$1" ;;
        esac
    done
    [[ "$version" =~ ^[a-zA-Z0-9][a-zA-Z0-9._-]*$ ]] || fail '版本号格式无效'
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
    local binary_kb=0 config_kb=0 target_need temp_need=262144
    while [[ ! -d "$target" ]]; do target=$(dirname "$target"); done
    [[ -d "$temporary" ]] || fail '临时目录不存在，请检查 TMPDIR'
    target_free=$(df -Pk "$target" | awk 'END {print $4}')
    temp_free=$(df -Pk "$temporary" | awk 'END {print $4}')
    target_device=$(df -Pk "$target" | awk 'END {print $1}')
    temp_device=$(df -Pk "$temporary" | awk 'END {print $1}')
    [[ "$target_free" =~ ^[0-9]+$ && "$temp_free" =~ ^[0-9]+$ ]] || fail '无法确定磁盘可用空间'
    [[ ! -f "$install_dir/XrayR" ]] || binary_kb=$(du -sk "$install_dir/XrayR" | awk '{print $1}')
    [[ ! -d "$config_dir" ]] || config_kb=$(du -sk "$config_dir" | awk '{print $1}')
    [[ "$binary_kb" =~ ^[0-9]+$ && "$config_kb" =~ ^[0-9]+$ ]] || fail '无法估算升级备份空间'
    target_need=$((262144 + 2 * binary_kb + config_kb))
    if [[ "$target_device" == "$temp_device" ]]; then
        target_need=$((target_need + temp_need))
        [[ "$target_free" -ge "$target_need" ]] || fail "磁盘空间不足：下载、解压和备份预计至少需要 $((target_need / 1024 + 1)) MB，可用 $((target_free / 1024)) MB。请清理空间后重试；未替换现有程序。"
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

install_release() {
    local was_running=0 file candidate had_binary=0
    check_install_space
    work_dir=$(mktemp -d)
    trap '[[ -z "$work_dir" ]] || rm -rf -- "$work_dir"' EXIT
    local base="https://github.com/$repo/releases/download/$version"
    info "下载 XrayR $version ($asset)…"
    curl -fsSL --retry 3 "$base/$asset" -o "$work_dir/$asset"
    curl -fsSL --retry 3 "$base/SHA256SUMS" -o "$work_dir/SHA256SUMS"
    verify_archive
    download_manager
    mkdir "$work_dir/unpacked"
    unzip -oq "$work_dir/$asset" -d "$work_dir/unpacked" </dev/null || fail '解压失败，请检查磁盘空间；未替换现有程序'
    [[ -f "$work_dir/unpacked/XrayR" && ! -L "$work_dir/unpacked/XrayR" ]] || fail '发行包缺少常规程序文件'
    chmod 0755 "$work_dir/unpacked/XrayR"
    "$work_dir/unpacked/XrayR" version || fail '新程序无法运行，未修改现有安装'
    case "$template" in
        default) candidate="config_sspanel_metron_default.yml.example" ;;
        ws-tls) candidate="config_sspanel_metron_ws_tls.yml.example" ;;
        protocols) candidate="config_sspanel_metron_protocols.yml.example" ;;
    esac
    if [[ "$template" == default && ! -f "$work_dir/unpacked/$candidate" && ! -e "$config_dir/config.yml" ]]; then
        curl -fsSL --retry 3 "https://raw.githubusercontent.com/$repo/master/release/config/$candidate" -o "$work_dir/unpacked/$candidate"
    fi
    [[ -e "$config_dir/config.yml" || -f "$work_dir/unpacked/$candidate" ]] || fail '发行包缺少所选配置模板'
    if systemctl is-active --quiet XrayR.service; then was_running=1; fi
    install -d -m 0755 "$install_dir" "$unit_dir" "$(dirname "$bin_link")"
    install -d -m 0700 "$config_dir"
    if [[ -f "$install_dir/XrayR" ]]; then
        backup_dir=$(mktemp -d "$install_dir/upgrade-backup.XXXXXXXX")
        chmod 0700 "$backup_dir"
        cp -a "$install_dir/XrayR" "$backup_dir/XrayR"
        [[ ! -d "$config_dir" ]] || cp -a "$config_dir" "$backup_dir/config"
        [[ ! -f "$unit_dir/XrayR.service" ]] || cp -a "$unit_dir/XrayR.service" "$backup_dir/XrayR.service"
        info "升级备份（含配置和证书，仅保存在本机）：$backup_dir"
        had_binary=1
        install -m 0755 "$install_dir/XrayR" "$install_dir/XrayR.previous"
    fi
    install -m 0755 "$work_dir/unpacked/XrayR" "$install_dir/XrayR.new"
    mv -f "$install_dir/XrayR.new" "$install_dir/XrayR"
    if [[ ! -e "$config_dir/config.yml" ]]; then
        install -m 0600 "$work_dir/unpacked/$candidate" "$config_dir/config.yml"
    fi
    for file in dns.json route.json custom_inbound.json custom_outbound.json rulelist geoip.dat geosite.dat; do
        if [[ ! -e "$config_dir/$file" && -f "$work_dir/unpacked/$file" ]]; then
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
    # Legacy fwcloud units use -config; Cobra expects --config in 1.0.0.
    if [[ -f "$unit_dir/XrayR.service" ]] && sed -n '/^ExecStart=.* -config[ =]/p' "$unit_dir/XrayR.service" | read -r _; then
        cp -p "$unit_dir/XrayR.service" "$work_dir/XrayR.service.original"
        sed '/^ExecStart=/s/ -config\([ =]\)/ --config\1/g' "$unit_dir/XrayR.service" > "$work_dir/XrayR.service"
        cat "$work_dir/XrayR.service" > "$unit_dir/XrayR.service"
        info '已兼容旧服务启动参数：-config → --config。'
    fi
    systemctl daemon-reload
    if [[ "$was_running" == 1 && "$restart_running" == 1 ]]; then
        if ! systemctl restart XrayR.service || ! wait_service; then
            if [[ "$had_binary" == 1 ]]; then
                mv -f "$install_dir/XrayR.previous" "$install_dir/XrayR"
                if [[ -f "$work_dir/XrayR.service.original" ]]; then
                    cat "$work_dir/XrayR.service.original" > "$unit_dir/XrayR.service"
                    systemctl daemon-reload
                fi
                systemctl restart XrayR.service || true
            fi
            fail '新版本重启失败，已尝试恢复旧程序；请检查 journalctl -u XrayR'
        fi
    fi
    install_manager
    info "XrayR $version 安装完成；现有配置和证书保持不变。"
    info "首次安装请编辑 $config_dir/config.yml，填写面板信息和证书，再运行："
    info 'systemctl enable --now XrayR.service'
    info '查看日志：journalctl -u XrayR.service -f'
}

wait_service() {
    # systemctl restart can succeed before a Type=simple process exits.
    local check
    for check in 1 2 3 4 5; do
        sleep 2
        systemctl is-active --quiet XrayR.service || return 1
    done
}

download_manager() {
    curl -fsSL --retry 3 "https://raw.githubusercontent.com/$repo/master/XrayR.sh" -o "$work_dir/manager.sh"
    bash -n "$work_dir/manager.sh" || fail '管理脚本语法检查失败'
}
install_manager() {
    install -d -m 0755 "$install_dir" "$(dirname "$bin_link")"
    install -m 0755 "$work_dir/manager.sh" "$install_dir/manager.sh.new"
    mv -f "$install_dir/manager.sh.new" "$install_dir/manager.sh"
    ln -sfn "$install_dir/manager.sh" "$bin_link"
    ln -sfn "$install_dir/manager.sh" "$(dirname "$bin_link")/xrayr"
    # Replace the fwcloud manager too, including shells caching /usr/bin/xrayr.
    local name path
    for name in XrayR xrayr; do
        path="$legacy_bin_dir/$name"
        if [[ -L "$path" && ( "$(readlink "$path")" == "$legacy_bin_dir/XrayR" || "$(readlink "$path")" == "$install_dir/manager.sh" ) ]] ||
           { [[ -f "$path" ]] && grep -q 'XrayR' "$path"; }; then
            if [[ -n "$backup_dir" ]]; then cp -a "$path" "$backup_dir/legacy-$name"; fi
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
