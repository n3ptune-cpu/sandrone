#!/usr/bin/env python3
"""Local-only Pocket ID setup; no secrets on command line or in Git."""
import getpass, json, os, pathlib, pwd, re, socket, subprocess, sys, tempfile
if os.geteuid()==0:
    raise SystemExit('Run as the unprivileged Sandrone service account.')
home=pathlib.Path.home(); directory=home/'.config/nsx-agent-console'; dest=directory/'pocket-id.json'; binary=home/'.local/bin/nsx-agent-console'
# The fresh-install wizard writes a simple private environment file. Read only known deployment keys.
envfile=directory/'deployment.env'
if envfile.is_file():
    for line in envfile.read_text().splitlines():
        key, sep, value=line.partition('=')
        if sep and key.startswith('SANDRONE_'): os.environ.setdefault(key,value)
import shutil
os.environ['PATH']=str(home/'.local/bin')+':'+os.environ.get('PATH','')
noca=shutil.which('noca')
if not noca: raise SystemExit('NOCA not found on PATH.')
os.environ['PATH']=str(home/'.local/bin')+':'+os.environ.get('PATH','')
if not (directory/'password').is_file(): raise SystemExit('Console configuration missing.')
if not sys.stdin.isatty(): raise SystemExit('Run from an interactive terminal so the client secret can be entered privately.')
print('Callback: https://'+os.environ.get('SANDRONE_PUBLIC_HOST','sandrone.example.com')+'/auth/callback')
print('Use a confidential client with a trusted, restricted Pocket ID group. Leave PAR requirement off. Keep groups scope enabled.')
print('The local console password remains available. The issuer must use HTTPS and have a trusted TLS certificate.')
def idle():
    ss=json.loads(subprocess.check_output([str(noca),'-o','json','sandbox','list'],timeout=60))['sandboxes']
    if not ss: raise SystemExit('Cannot verify sandbox list.')
    for s in ss:
        name=s['id']
        if not re.fullmatch(r'[a-z0-9][a-z0-9-]{0,18}',name): raise SystemExit('Invalid sandbox inventory.')
        tasks=json.loads(subprocess.check_output([str(noca),'task','list',name],timeout=60))['tasks']
        if not isinstance(tasks,list) or any(t.get('state',t.get('status')) not in ('completed','succeeded','failed','stopped') for t in tasks): raise SystemExit('Finish active tasks before changing authentication.')
if dest.exists():
    print('An existing Pocket ID configuration will be replaced only after discovery succeeds.')
issuer=input('Pocket ID issuer URL (e.g. https://id.example.com): ').strip().rstrip('/')
if issuer.endswith('/.well-known/openid-configuration'): issuer=issuer.removesuffix('/.well-known/openid-configuration').rstrip('/')
client_id=input('Client ID: ').strip(); secret=getpass.getpass('Client secret (hidden): '); group=input('Exact allowed group name [sandrone-admins]: ').strip() or 'sandrone-admins'
if not issuer or not client_id or not secret: raise SystemExit('Missing configuration. Nothing changed.')
fd, tmp=tempfile.mkstemp(prefix='.pocket-id-',dir=directory);tmp=pathlib.Path(tmp)
try:
    with os.fdopen(fd,'w') as f: json.dump(dict(issuer=issuer,client_id=client_id,client_secret=secret,allowed_group=group),f);f.flush();os.fsync(f.fileno())
    subprocess.run([str(binary),'--check-oidc',str(tmp)],check=True)
    idle()
    if input('Enable Pocket ID and restart the console? [y/N]: ').lower()!='y': raise SystemExit('Cancelled. Nothing changed.')
    idle()
    if dest.is_symlink() or (dest.exists() and (not dest.is_file() or dest.stat().st_mode & 0o077)): raise SystemExit('Unsafe existing configuration permissions.')
    previous=dest.read_bytes() if dest.exists() else None
    os.replace(tmp,dest)
    try:
        subprocess.run(['systemctl','--user','restart','nsx-agent-console.service'],check=True)
        subprocess.run(['systemctl','--user','is-active','--quiet','nsx-agent-console.service'],check=True)
    except subprocess.CalledProcessError:
        if previous is None: dest.unlink(missing_ok=True)
        else:
            fd, backup=tempfile.mkstemp(prefix='.pocket-restore-',dir=directory)
            with os.fdopen(fd,'wb') as f:f.write(previous)
            os.replace(backup,dest)
        subprocess.run(['systemctl','--user','restart','nsx-agent-console.service'],check=False)
        raise SystemExit('Restart failed; restored previous authentication configuration.')
    print('Configured. Open Sandrone in a private window and test Pocket ID. The old password still works.')
finally: tmp.unlink(missing_ok=True)
