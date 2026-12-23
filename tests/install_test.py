"""Offline installer checks: all downloads and service operations are mocked."""
import hashlib
import pathlib
import subprocess
import tempfile
import zipfile

script = pathlib.Path(__file__).resolve().parents[1] / 'install.sh'
with tempfile.TemporaryDirectory(prefix='xrayr-install-test-') as temp:
    root = pathlib.Path(temp)
    archive = root / 'XrayR-linux-amd64.zip'
    with zipfile.ZipFile(archive, 'w') as z:
        z.writestr('XrayR', '#!/bin/sh\necho "XrayR 1.0.3 (offline fixture)"\n')
        z.writestr('XrayR.sh', (script.parent / 'XrayR.sh').read_bytes())
        z.writestr('route.json', 'new default')
        z.writestr('dns.json', 'new default')
        z.writestr('config_sspanel_metron_ws_tls.yml.example', 'template: ws-tls\n')
        z.writestr('config_sspanel_metron_protocols.yml.example', 'template: protocols\n')
    (root / 'XrayR.sh').write_text((script.parent / 'XrayR.sh').read_text())
    checksum = hashlib.sha256(archive.read_bytes()).hexdigest()
    (root / 'SHA256SUMS').write_text(checksum + '  ' + archive.name + '\n')
    harness = r'''
source "$1"
fixture="$2"
install_dir="$fixture/bin"
config_dir="$fixture/config"
unit_dir="$fixture/units"
bin_link="$fixture/links/XrayR"
legacy_bin_dir="$fixture/legacy-bin"
sleep() { :; }
check_install_space() { :; }
version=1.0.3
asset=XrayR-linux-amd64.zip
template=protocols
curl() { local url="$4"; cp "$fixture/${url##*/}" "$6"; }
systemctl() { if [[ "$1" == is-active ]]; then return 1; fi; echo "$*" >> "$fixture/service-calls"; }
install_release
'''
    def run():
        return subprocess.run(['bash', '-c', harness, 'test', str(script), str(root)], capture_output=True, text=True)
    first = run()
    assert first.returncode == 0, first.stderr
    config = root / 'config/config.yml'
    assert (root / 'links/xrayr').is_symlink()
    assert (root / 'links/XrayR').resolve() == (root / 'bin/manager.sh').resolve()
    assert config.exists(), (first.stdout, first.stderr, list(root.rglob("*")))
    assert config.read_text() == 'template: protocols\n'
    assert (root / 'service-calls').read_text().count('enable XrayR.service') == 1
    assert 'start XrayR.service' not in (root / 'service-calls').read_text()
    config.write_text('existing: keep\n')
    config.parent.chmod(0o750)
    config.chmod(0o640)
    config_stat = config.stat()
    unit = root / 'units/XrayR.service'
    unit.write_text('existing unit\n')
    second = run()
    assert second.returncode == 0, second.stderr
    assert config.read_text() == 'existing: keep\n'
    assert config.parent.stat().st_mode & 0o777 == 0o750
    assert config.stat().st_mode & 0o777 == 0o640
    assert config.stat().st_ino == config_stat.st_ino
    assert unit.read_text() == 'existing unit\n'
    assert 'restart' not in (root / 'service-calls').read_text()
    assert (root / 'service-calls').read_text().count('enable XrayR.service') == 1
    (root / 'bin/XrayR').write_text('previous program\n')
    # A fwcloud 0.9.0 installation: preserve all local configuration while
    # migrating the one incompatible CLI flag and both old manager paths.
    legacy = root / 'legacy-bin'
    legacy.mkdir()
    (legacy / 'XrayR').write_text('#!/bin/bash\n# XrayR legacy manager\n')
    if not (legacy / 'xrayr').exists():  # macOS may use a case-insensitive volume
        (legacy / 'xrayr').symlink_to(legacy / 'XrayR')
    old_unit = '[Service]\nWorkingDirectory=/usr/local/XrayR/\nExecStart=/usr/local/XrayR/XrayR -config /etc/XrayR/config.yml\nRestartSec=10\n'
    unit.write_text(old_unit)
    (root / 'config/cert').mkdir()
    (root / 'config/cert/example.key').write_text('fictional-test-key\n')
    (root / 'config/route.json').write_text('{"rules": []}\n')
    active_harness = harness.replace('if [[ "$1" == is-active ]]; then return 1; fi;', 'if [[ "$1" == is-active ]]; then return 0; fi;')
    upgraded = subprocess.run(['bash', '-c', active_harness, 'test', str(script), str(root)], capture_output=True, text=True)
    assert upgraded.returncode == 0, upgraded.stderr
    assert unit.read_text() == old_unit.replace(' -config ', ' --config ')
    assert config.read_text() == 'existing: keep\n'
    assert (root / 'config/cert/example.key').read_text() == 'fictional-test-key\n'
    assert (root / 'config/route.json').read_text() == '{"rules": []}\n'
    assert (legacy / 'XrayR').resolve() == (root / 'bin/manager.sh').resolve()
    assert (legacy / 'xrayr').resolve() == (root / 'bin/manager.sh').resolve()
    assert not list((root / 'bin').glob('upgrade-backup.*'))
    assert not (root / 'bin/XrayR.previous').exists()
    (legacy / 'XrayR').unlink()
    standalone = b'\x7fELF\x00XrayR'
    (legacy / 'XrayR').write_bytes(standalone)
    assert run().returncode == 0
    assert not (legacy / 'XrayR').is_symlink() and (legacy / 'XrayR').read_bytes() == standalone
    # Explicit delay, an inactive service and three previous versions must retain all local settings.
    (root / 'config/dns.json').unlink()
    (root / 'config/dns.json').symlink_to('custom-dns.json')
    (root / 'config/custom-dns.json').write_text('custom DNS')
    for old in ('1.0.0', '1.0.1', '1.0.2'):
        (root / 'bin/XrayR').write_text('previous '+old)
        (root / 'service-calls').write_text('')
        defer = active_harness.replace('version=1.0.3', 'version=1.0.3\nrestart_running=0')
        ready = subprocess.run(['bash','-c',defer,'test',str(script),temp], capture_output=True,text=True)
        assert ready.returncode == 0 and '暂缓重启' in ready.stdout, ready.stderr
        assert 'restart' not in (root / 'service-calls').read_text()
        assert '1.0.3' in (root / 'bin/XrayR').read_text()
        assert (root / 'config/dns.json').is_symlink() and (root / 'config/dns.json').read_text() == 'custom DNS'
        assert config.stat().st_ino == config_stat.st_ino and config.read_text() == 'existing: keep\n'
        assert (root / 'config/cert/example.key').read_text() == 'fictional-test-key\n'
        assert (root / 'config/route.json').read_text() == '{"rules": []}\n'
    # A delayed exit restores the previous executable and original startup flag.
    (root / 'bin/XrayR').write_text('original executable')
    unit.write_text(old_unit)
    delayed = harness.replace('if [[ "$1" == is-active ]]; then return 1; fi;', 'if [[ "$1" == is-active ]]; then [[ ! -e "$fixture/started" ]]; return; fi; if [[ "$1" == restart ]]; then touch "$fixture/started"; fi;')
    failed = subprocess.run(['bash', '-c', delayed, 'test', str(script), str(root)], capture_output=True, text=True)
    assert failed.returncode != 0
    assert (root / 'bin/XrayR').read_text() == 'original executable'
    assert unit.read_text() == old_unit
    assert '旧程序已恢复' in failed.stderr
    rollback_harness = harness.replace('if [[ "$1" == is-active ]]; then return 1; fi;', 'if [[ "$1" == is-active ]]; then return 0; fi; if [[ "$1" == restart && ! -e "$fixture/restart-failed" ]]; then touch "$fixture/restart-failed"; return 1; fi;')
    rollback = subprocess.run(['bash', '-c', rollback_harness, 'test', str(script), str(root)], capture_output=True, text=True)
    assert rollback.returncode != 0
    assert '已回退' in rollback.stderr
    assert (root / 'bin/XrayR').read_text() == 'original executable'
    assert unit.read_text() == old_unit
    assert not list((root / 'bin').glob('.upgrade.*'))
    wrong_version = subprocess.run(['bash','-c',harness.replace('version=1.0.3','version=1.0.1'),'test',str(script),temp],capture_output=True,text=True)
    assert wrong_version.returncode != 0 and '版本不符' in wrong_version.stderr
    assert (root / 'bin/XrayR').read_text() == 'original executable'
    assert unit.read_text() == old_unit
    assert run().returncode == 0
    (root / 'SHA256SUMS').write_text('0' * 64 + '  ' + archive.name + '\n')
    before = (root / 'bin/XrayR').read_bytes()
    rejected = run()
    assert rejected.returncode != 0
    assert (root / 'bin/XrayR').read_bytes() == before
    one_line = subprocess.run(['bash', '-c', 'bash <(cat "$1") --help', 'test', str(script)], capture_output=True, text=True)
    assert one_line.returncode == 0 and '--version 1.0.3' in one_line.stdout and '--local-dir' in one_line.stdout
    # No network or package manager in local mode, even without a CA bundle.
    local_dir = root / 'local release'
    local_dir.mkdir()
    (local_dir / archive.name).write_bytes(archive.read_bytes())
    sums = local_dir / 'SHA256SUMS'
    sums.write_text(checksum + '  ' + archive.name + '\n')
    config.rename(root / 'config/node.yml')
    config.symlink_to('node.yml')
    custom = '[Service]\nUser=example\nExecStart=/usr/local/XrayR/XrayR -config=/etc/XrayR/node.yml\nRestartSec=7\n'
    unit.write_text(custom)
    local_setup = r'''
version=latest
curl() { touch "$fixture/network"; return 1; }
apt-get() { touch "$fixture/network"; return 1; }
has_ca_bundle() { return 1; }
shift 2
parse_args "$@"
ensure_dependencies
resolve_version
install_release
'''
    def offline(*args, refuse_lock=False):
        setup = harness.rsplit('\ninstall_release', 1)[0] + '\n'
        if refuse_lock:
            setup += 'flock() { return 1; }\n'
        cmd = ['bash', '-c', setup + local_setup, 'test', str(script), temp, '--local-dir', str(local_dir), *args]
        result = subprocess.run(cmd, capture_output=True, text=True)
        assert not (root / 'network').exists()
        return result
    pinned = ['--version', '1.0.3']
    assert offline().returncode != 0
    assert offline(*pinned, '--menu-only').returncode != 0
    assert '升级锁' in offline(*pinned, refuse_lock=True).stderr
    sums.unlink()
    assert offline(*pinned).returncode != 0
    sums.write_text('0' * 64 + '  ' + archive.name + '\n')
    assert '校验失败' in offline(*pinned).stderr
    assert unit.read_text() == custom and (root / 'bin/XrayR').read_bytes() == before
    sums.write_text(checksum + '  ' + archive.name + '\n')
    assert offline(*pinned).returncode == 0
    assert unit.read_text() == custom.replace(' -config=', ' --config=')
    assert config.is_symlink() and config.stat().st_ino == config_stat.st_ino
    assert config.read_text() == 'existing: keep\n'
    assert not list((root / 'bin').glob('.upgrade.*'))
print('Local package checks passed: offline upgrade, lock, linked config, -config=, missing and mismatched sums.')
print('Installer checks passed: legacy units, 1.0.0/1.0.1/1.0.2 upgrades, config/cert preservation, deferred restarts, rollback and version/checksum rejection.')

menu = (script.parent / 'XrayR.sh').read_text()
update = menu[menu.index('\nupdate() {'):menu.index('\nconfig() {')]
for args,expected,code in [('0','',0), ('0 1.0.3 --no-restart','--version 1.0.3 --no-restart',0),
                           ('0 --no-restart','--no-restart',0),('0 1.0.3','--version 1.0.3',13)]:
    mock = 'run_installer() { echo "$*"; return %s; }\n' % code
    result = subprocess.run(['bash','-c',mock+update+'\nupdate '+args],capture_output=True,text=True)
    assert result.returncode == code and result.stdout.strip() == expected, result
print('Menu checks passed: version selection, deferred restart, installer error status.')

# Dependency setup is fully mocked: no package manager is actually executed.
with tempfile.TemporaryDirectory(prefix='xrayr-preflight-test-') as temp:
    setup = r'''source "$1"
fixture="$2"
manager="$3"
has_ca_bundle() { return 0; }
command() {
    if [[ "$1" == -v ]]; then
        case "$2" in
            unzip) [[ -f "$fixture/installed" ]]; return ;;
            apt-get|dnf|yum) [[ "$2" == "$manager" ]]; return ;;
        esac
        return 0
    fi
    builtin command "$@"
}
apt-get() { echo "apt-get $*" >> "$fixture/packages"; [[ "$1" != install ]] || touch "$fixture/installed"; }
dnf() { echo "dnf $*" >> "$fixture/packages"; touch "$fixture/installed"; }
yum() { echo "yum $*" >> "$fixture/packages"; touch "$fixture/installed"; }
ensure_dependencies
'''
    fixture = pathlib.Path(temp)
    for manager in ['apt-get', 'dnf', 'yum']:
        (fixture / 'installed').unlink(missing_ok=True)
        result = subprocess.run(['bash', '-c', setup, 'test', str(script), temp, manager], text=True, capture_output=True)
        assert result.returncode == 0, result.stderr
        assert 'unzip' in (fixture / 'packages').read_text()
    # Existing dependencies should not invoke any package manager.
    (fixture / 'packages').unlink()
    result = subprocess.run(['bash', '-c', setup, 'test', str(script), temp, 'apt-get'], text=True, capture_output=True)
    assert result.returncode == 0 and not (fixture / 'packages').exists()
    low_space = r'''source "$1"
install_dir="$2/install"
config_dir="$2/config"
TMPDIR="$2"
df() { printf 'Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/test 1000000 900000 100000 90%% /\n'; }
check_install_space
'''
    result = subprocess.run(['bash', '-c', low_space, 'test', str(script), temp], text=True, capture_output=True)
    assert result.returncode != 0 and '磁盘空间不足' in result.stderr
print('Preflight checks passed: apt/dnf/yum dependency setup, no-op when ready, low-space refusal.')
