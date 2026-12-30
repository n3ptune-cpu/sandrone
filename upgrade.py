#!/usr/bin/env python3
"""Upgrade an existing native Sandrone operator. Never modify NOCA or network policy."""
import argparse
import ipaddress
import json
import os
import pathlib
import re
import shutil
import stat
import subprocess
import tempfile
import time

ROOT = pathlib.Path(__file__).resolve().parent
SERVICE = 'nsx-agent-console.service'
TERMINAL = {'completed', 'succeeded', 'failed', 'stopped'}
KEYS = {
    'SANDRONE_LISTEN': ('main.go', 'address'),
    'SANDRONE_PUBLIC_HOST': ('main.go', 'publicHost'),
    'SANDRONE_TRUSTED_PROXY': ('main.go', 'trustedProxy'),
    'SANDRONE_PRIMARY_SANDBOX': ('main.go', 'target'),
    'SANDRONE_PRIMARY_VM': ('targets.go', 'primaryVM'),
    'SANDRONE_CONTROLLER_HOST': ('deployment.go', 'controllerHost'),
    'SANDRONE_LABEL': ('deployment.go', 'deploymentLabel'),
}
DROPIN = '[Service]\nEnvironmentFile=%h/.config/nsx-agent-console/deployment.env\n'

def run(args, *, cwd=None, timeout=180, env=None, capture=True):
    return subprocess.run(args, cwd=cwd, timeout=timeout, env=env, check=True,
                          text=True, stdout=subprocess.PIPE if capture else None).stdout

def ctl(*args, capture=True):
    return run(['systemctl', '--user', *args], timeout=120, capture=capture)

def regular(path, private=False):
    st = path.lstat()
    if not stat.S_ISREG(st.st_mode) or (private and (st.st_uid != os.getuid() or st.st_mode & 0o077)):
        raise ValueError(f'Unsafe file: {path}')
    return path

def source_version(source):
    marker = source / 'VERSION'
    if marker.exists():
        return regular(marker).read_text().strip()
    if re.search(r'(?<![\w.])v0\.8\.0(?![\w.-])', regular(source/'web/index.html').read_text()):
        return 'v0.8.0'
    raise ValueError('Cannot identify legacy v0.8.0 source. Install the supported baseline first.')

def validate_deployment(values):
    if set(values) != set(KEYS):
        raise ValueError('Incomplete deployment settings')
    if not all(isinstance(v, str) and 0 < len(v) <= 253 and not re.search(r'[\x00-\x20\x7f"\\]', v) for v in values.values()):
        raise ValueError('Deployment values must be simple, nonempty literals')
    listen = values['SANDRONE_LISTEN']
    match = re.fullmatch(r'(\[[0-9a-fA-F:]+\]|[0-9.]+):([0-9]{1,5})', listen)
    if not match:
        raise ValueError('Expected an explicit IP:port listener')
    host, port = match.groups()
    if ipaddress.ip_address(host.strip('[]')).is_unspecified or not 1024 <= int(port) <= 65535:
        raise ValueError('Wildcard or invalid listener')
    for k in ('SANDRONE_TRUSTED_PROXY', 'SANDRONE_CONTROLLER_HOST'):
        if ipaddress.ip_address(values[k]).is_unspecified:
            raise ValueError('Wildcard controller or proxy')
    h = values['SANDRONE_PUBLIC_HOST']
    if not re.fullmatch(r'[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?', h) or '..' in h:
        raise ValueError('Invalid public hostname')
    if not re.fullmatch(r'[a-z0-9][a-z0-9-]{0,18}', values['SANDRONE_PRIMARY_SANDBOX']):
        raise ValueError('Invalid primary sandbox')
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9._-]{0,127}', values['SANDRONE_PRIMARY_VM']):
        raise ValueError('Invalid primary VM')
    if not re.fullmatch(r'[A-Za-z0-9._-]{1,80}', values['SANDRONE_LABEL']):
        raise ValueError('Invalid deployment label')
    return host.strip('[]'), int(port)

def deployment_from(source, environ):
    values = {}
    for key, (filename, name) in KEYS.items():
        if key in environ:
            values[key] = environ[key]
            continue
        data = regular(source/filename).read_text()
        matches = re.findall(r'(?m)^var\s+'+name+r'\s*=\s*("(?:[^"\\]|\\.)*")\s*$', data)
        if len(matches) != 1:
            raise ValueError(f'Cannot recover {key} from the running deployment')
        values[key] = json.loads(matches[0])
    validate_deployment(values)
    return values

def process_env(binary):
    pid = int(ctl('show', SERVICE, '-p', 'MainPID', '--value').strip())
    if pid <= 1 or pathlib.Path(f'/proc/{pid}/exe').resolve() != binary.resolve():
        raise ValueError('The running service does not use the expected installed executable')
    raw = pathlib.Path(f'/proc/{pid}/environ').read_bytes().split(b'\0')
    allowed = set(KEYS) | {'CONSOLE_SECRET_FILE'}
    env = {}
    for item in raw:
        k, sep, v = item.partition(b'=')
        if sep and k.decode('ascii', 'ignore') in allowed:
            env[k.decode('ascii')] = v.decode('utf-8')
    return pid, env

def check_listener(host, port, pid, runner=run):
    """Check the exact service-owned socket without bypassing a proxy-only firewall."""
    output = runner(['ss', '-H', '-ltnp'], timeout=10)
    expected_ip = ipaddress.ip_address(host)
    for line in output.splitlines():
        fields = line.split(None, 5)
        if len(fields) != 6 or fields[0] != 'LISTEN':
            continue
        endpoint, sep, local_port = fields[3].rpartition(':')
        if not sep or local_port != str(port):
            continue
        try:
            actual_ip = ipaddress.ip_address(endpoint.strip('[]'))
        except ValueError:
            continue
        if actual_ip == expected_ip and re.search(r'\bpid='+str(pid)+r'(?=[,)])', fields[5]):
            return
    raise ValueError(f'Cannot verify listener {host}:{port} owned by service PID {pid}; inspect ss -ltnp and the service journal')

def check_idle(values, runner=run):
    ss = json.loads(runner(['noca','-o','json','sandbox','list'], timeout=60)).get('sandboxes')
    if not isinstance(ss,list) or not ss:
        raise ValueError('Cannot verify sandbox inventory')
    primary = [s for s in ss if s.get('id') == values['SANDRONE_PRIMARY_SANDBOX']]
    if len(primary) != 1 or primary[0].get('linked_vm') != values['SANDRONE_PRIMARY_VM']:
        raise ValueError('Primary sandbox binding changed')
    for s in ss:
        name = s.get('id','')
        if (not re.fullmatch(r'[a-z0-9][a-z0-9-]{0,18}',name)
            or s.get('state') != 'ready' or s.get('interface') != 'regular'
            or s.get('agent_runtime') != 'native' or s.get('image_verification_skipped')):
            raise ValueError('All sandboxes must be ready, verified native regular sandboxes')
        tasks = json.loads(runner(['noca','task','list',name],timeout=60)).get('tasks')
        if not isinstance(tasks,list) or any(t.get('state',t.get('status')) not in TERMINAL for t in tasks):
            raise ValueError(f'Finish or stop active tasks in {name} before upgrading')

def check_schedules(cfg):
    p = cfg/'schedules.json'
    if not p.exists() and not p.is_symlink():
        return
    regular(p, private=True)
    if p.stat().st_size > 1<<20:
        raise ValueError('Invalid schedule store')
    schedules = json.loads(p.read_bytes())
    if not isinstance(schedules,list) or any(not isinstance(s,dict) or s.get('enabled') is not False for s in schedules):
        raise ValueError('Disable all schedules in Sandrone before upgrading; existing schedules are retained')

def environment_text(values):
    return ''.join(f'{k}={values[k]}\n' for k in KEYS)

def check_envfile(path, values):
    if not path.exists() and not path.is_symlink():
        return False
    regular(path, private=True)
    if path.stat().st_size > 8192:
        raise ValueError('Unexpected deployment.env')
    found = {}
    for line in path.read_text().splitlines():
        if not line.strip() or line.lstrip().startswith('#'):
            continue
        k, sep, v = line.partition('=')
        if not sep or k not in KEYS or k in found:
            raise ValueError('Unexpected deployment.env syntax; inspect configuration manually')
        found[k] = v
    if found != values:
        raise ValueError('deployment.env differs from the effective running deployment; no changes applied')
    return True

def write_new(path, data):
    f=path.open('x')
    try:
        with f:
            os.fchmod(f.fileno(),0o600)
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
    except BaseException:
        path.unlink(missing_ok=True)
        raise

def copy_source(root, stage):
    # Fixed allowlist: no local configuration, .git, task history, or arbitrary web assets.
    paths = [root/x for x in ('VERSION','UPGRADE_FROM','go.mod','go.sum','Dockerfile.build','.gitignore','.dockerignore')]
    for pattern in ('*.go','*.py','*.sh','*.md','*.conf','*.ps1','web/index.html','web/app.js','web/style.css','.github/workflows/*.yml'):
        paths.extend(root.glob(pattern))
    for p in paths:
        regular(p)
        dest = stage/p.relative_to(root)
        dest.parent.mkdir(parents=True,exist_ok=True)
        shutil.copy2(p,dest)
    for required in ('main.go','web/index.html','web/app.js','web/style.css','upgrade.py'):
        if not (stage/required).is_file():
            raise ValueError(f'Release missing {required}')

def go_requirements(root, env):
    data=json.loads(run(['go','mod','edit','-json'],cwd=root,env=env))
    if data.get('Replace') or data.get('Exclude'):
        raise ValueError('Go replacement/exclusion directives require manual migration')
    return {r['Path']:r['Version'] for r in data.get('Require',[])}

def build(root, old, stage, output, env):
    copy_source(root,stage)
    required=go_requirements(stage,env)
    actual=go_requirements(old,env)
    if any(actual.get(p)!=v for p,v in required.items()):
        raise ValueError('Release dependency versions differ from installed lock; use a compatible upgrade')
    for name in ('go.mod','go.sum'):
        shutil.copy2(regular(old/name),stage/name)
    if not (old/'web/novnc/core/rfb.js').is_file():
        raise ValueError('Existing noVNC bundle missing')
    if (old/'web/novnc').is_symlink() or any(p.is_symlink() for p in (old/'web/novnc').rglob('*')):
        raise ValueError('Unexpected symlink in existing noVNC bundle')
    shutil.copytree(old/'web/novnc',stage/'web/novnc')
    run(['go','mod','edit','-module','github.com/n3ptune-cpu/sandrone'],cwd=stage,env=env)
    print('Running Go tests with the existing dependency lock...',flush=True)
    run(['go','test','-mod=readonly','-p','1','./...'],cwd=stage,env=env,timeout=900,capture=False)
    if shutil.which('node'):
        run(['node','--check','web/app.js'],cwd=stage,env=env,capture=False)
    run(['python3','-m','unittest','-v','test_release_update','test_upgrade'],cwd=stage,env=env,timeout=120,capture=False)
    print('Building new executable...',flush=True)
    run(['go','build','-mod=readonly','-p','1','-trimpath','-o',str(output),'.'],cwd=stage,env=env,timeout=900,capture=False)
    run([str(output),'--check-vnc'],env=env,timeout=30,capture=False)

def replace_binary(src,dest):
    fd,tmp=tempfile.mkstemp(prefix='.sandrone-binary-',dir=dest.parent)
    os.close(fd)
    p=pathlib.Path(tmp)
    try:
        shutil.copyfile(src,p)
        p.chmod(0o700)
        os.replace(p,dest)
    finally:
        p.unlink(missing_ok=True)

def main():
    os.umask(0o077)
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--destination',type=pathlib.Path,help='Existing installed source directory (default: detect legacy or current path)')
    parser.add_argument('--check-only',action='store_true',help='Preflight and build/test only; no service or configuration changes')
    a=parser.parse_args()
    if os.geteuid()==0 or not os.isatty(0):
        raise ValueError('Run interactively as the existing unprivileged Sandrone operator')
    home=pathlib.Path.home()
    os.environ['PATH']=str(home/'.local/opt/go1.26.12/bin')+':'+str(home/'.local/bin')+':'+os.environ['PATH']
    for cmd in ('go','noca','systemctl','openssl','ss'):
        if not shutil.which(cmd):
            raise ValueError(f'Missing executable: {cmd}')
    choices=[p for p in (home/'src/NSX-Sandrone',home/'src/Sandrone') if p.is_dir()]
    if a.destination is None and len(choices)!=1:
        raise ValueError('Specify --destination for the existing source directory')
    dest=(a.destination or choices[0]).absolute()
    if dest.is_symlink() or not dest.is_dir() or dest.resolve()==ROOT or ROOT.is_relative_to(dest.resolve()):
        raise ValueError('Use a separate release checkout; do not run inside the installed source directory')
    cfg=home/'.config/nsx-agent-console'
    binary=home/'.local/bin/nsx-agent-console'
    regular(binary)
    regular(cfg/'password',private=True)
    if cfg.is_symlink() or cfg.stat().st_uid != os.getuid():
        raise ValueError('Unexpected configuration directory')
    old=source_version(dest)
    version=regular(ROOT/'VERSION').read_text().strip()
    expected=regular(ROOT/'UPGRADE_FROM').read_text().strip()
    from release_update import version_key
    if old!=expected or version_key(version)<=version_key(old):
        raise ValueError(f'Expected upgrade from {expected}, found {old}; target {version}')
    ctl('is-active','--quiet',SERVICE)
    pid,runtime=process_env(binary)
    if runtime.get('CONSOLE_SECRET_FILE')!=str(cfg/'password'):
        raise ValueError('Unexpected service secret-file location; manual migration needed')
    values=deployment_from(dest,runtime)
    host,port=validate_deployment(values)
    check_listener(host,port,pid)
    envfile=cfg/'deployment.env'
    exists_env=check_envfile(envfile,values)
    dropdir=home/'.config/systemd/user'/f'{SERVICE}.d'
    drop=dropdir/'90-sandrone-deployment.conf'
    exists_drop=drop.exists() or drop.is_symlink()
    if dropdir.is_symlink() or (exists_drop and regular(drop).read_text()!=DROPIN):
        raise ValueError('Unexpected existing deployment drop-in; no changes applied')
    check_idle(values)
    check_schedules(cfg)
    env=dict(os.environ,**values,CONSOLE_SECRET_FILE=str(cfg/'password'),GOPROXY='off',GOTOOLCHAIN='local',
             GOMAXPROCS='2',GOMEMLIMIT='768MiB',CGO_ENABLED='0',GOFLAGS='',GOWORK='off')
    print(f'Preflight: {old} -> {version}; current source: {dest}')
    print(f'Preserving https://{values["SANDRONE_PUBLIC_HOST"]}, listener {values["SANDRONE_LISTEN"]}, primary {values["SANDRONE_PRIMARY_SANDBOX"]} -> {values["SANDRONE_PRIMARY_VM"]}')
    with tempfile.TemporaryDirectory(prefix='.sandrone-upgrade-',dir=dest.parent) as tmp:
        work=pathlib.Path(tmp); stage=work/'source'; stage.mkdir()
        output=work/'new-binary'
        build(ROOT,dest,stage,output,env)
        if a.check_only:
            print('Preflight, build and VNC authentication succeeded. Nothing changed.')
            return
        print('The old source (including local Git history) and binary will be retained in a private rollback directory. The new installed source is a release snapshot, not a Git worktree.')
        if input(f'Type {version} to replace the application and restart the service: ').strip()!=version:
            print('Cancelled; nothing changed.'); return
        if source_version(dest)!=old or deployment_from(dest,process_env(binary)[1])!=values:
            raise ValueError('Running deployment changed during review')
        if check_envfile(envfile,values)!=exists_env or (drop.exists() or drop.is_symlink())!=exists_drop or (exists_drop and regular(drop).read_text()!=DROPIN):
            raise ValueError('Deployment configuration changed during review')
        check_idle(values);check_schedules(cfg)
        backup=pathlib.Path(tempfile.mkdtemp(prefix='.sandrone-rollback-',dir=dest.parent))
        shutil.copy2(binary,backup/'binary')
        print('Rollback directory:',backup,flush=True)
        stopped=old_moved=new_moved=binary_changed=env_created=drop_created=False
        try:
            stopped=True
            ctl('stop',SERVICE)
            check_idle(values);check_schedules(cfg)
            if not exists_env:
                write_new(envfile,environment_text(values));env_created=True
            if not exists_drop:
                dropdir.mkdir(parents=True,exist_ok=True)
                write_new(drop,DROPIN);drop_created=True
            os.rename(dest,backup/'source');old_moved=True
            os.rename(stage,dest);new_moved=True
            replace_binary(output,binary);binary_changed=True
            ctl('daemon-reload')
            ctl('start',SERVICE)
            time.sleep(2)
            ctl('is-active','--quiet',SERVICE)
            new_pid,after=process_env(binary)
            if any(after.get(k)!=v for k,v in values.items()):
                raise ValueError('Effective deployment settings changed after restart')
            if after.get('CONSOLE_SECRET_FILE')!=str(cfg/'password'):
                raise ValueError('Service secret-file location changed')
            check_listener(host,port,new_pid)
            print('Verified service-owned listener; test HTTPS through the existing reverse proxy.',flush=True)
        except BaseException:
            print('Upgrade failed; restoring prior application and settings.',flush=True)
            if stopped:
                ctl('stop',SERVICE)
            if binary_changed:
                replace_binary(backup/'binary',binary)
            if new_moved:
                os.rename(dest,backup/'failed-source')
            if old_moved:
                os.rename(backup/'source',dest)
            if drop_created:
                drop.unlink()
            if env_created:
                envfile.unlink()
            ctl('daemon-reload')
            if stopped:
                ctl('start',SERVICE)
            print('Previous application restored. Backup:',backup,flush=True)
            raise
        print(f'Sandrone {version} installed. Existing configuration and NOCA data retained.')
        print('Open the existing HTTPS address and sign in again. Verify Pocket ID, desktop view and a manual task before enabling schedules.')
        print('Previous source and executable:',backup)

if __name__=='__main__':
    try:
        main()
    except (ValueError,OSError,subprocess.SubprocessError) as e:
        raise SystemExit(str(e))
