#!/usr/bin/env python3
"""Migrate Sandrone VNC credentials to systemd's host/user-bound encryption.
Run locally as the NOCA operator with Sandrone stopped and all tasks idle.
Does not encrypt historic backups, NOCA state, OIDC configuration or the local login password.
"""
import hashlib,json,os,pathlib,re,stat,subprocess,sys,tempfile
CFG=pathlib.Path.home()/'.config/nsx-agent-console'
SERVICE='nsx-agent-console.service'
NAMES=re.compile(r'(?:vnc-password|desktop-[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.json)\Z')

def idle():
    if os.geteuid()==0 or not sys.stdin.isatty():raise ValueError('Run interactively as the unprivileged NOCA operator.')
    if subprocess.check_output(['systemctl','--user','show','-p','ActiveState','--value',SERVICE],text=True,timeout=10).strip() not in ('inactive','failed'):raise ValueError('Stop Sandrone first.')
    ss=json.loads(subprocess.check_output(['noca','-o','json','sandbox','list'],timeout=60))['sandboxes']
    if not ss:raise ValueError('No verified sandbox inventory.')
    for s in ss:
        name=s['id']
        if not re.fullmatch(r'[a-z0-9][a-z0-9-]{0,18}',name):raise ValueError('Unexpected sandbox ID.')
        tasks=json.loads(subprocess.check_output(['noca','task','list',name],timeout=60))['tasks']
        if not isinstance(tasks,list) or any(t.get('state',t.get('status')) not in ('completed','succeeded','failed','stopped') for t in tasks):raise ValueError('Finish or stop all tasks first.')
    if not CFG.is_dir() or CFG.is_symlink() or stat.S_IMODE(CFG.stat().st_mode)&0o077:raise ValueError('Configuration directory must be private.')

def read(p,limit):
    st=p.lstat()
    if not stat.S_ISREG(st.st_mode) or stat.S_IMODE(st.st_mode)!=0o600 or not 1<=st.st_size<=limit:raise ValueError('Unsafe credential file: '+p.name)
    return p.read_bytes()

def crypt(name,data,encrypt):
    label='sandrone-'+hashlib.sha256(name.encode()).hexdigest()
    args=['/usr/bin/systemd-creds','--user','encrypt' if encrypt else 'decrypt','--name='+label]
    if encrypt:args.append('--with-key=auto')
    return subprocess.run(args+['-','-'],input=data,stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,timeout=10,check=True).stdout

def main():
    os.umask(0o077);idle()
    names=sorted({p.name.removesuffix('.cred') for p in CFG.iterdir() if NAMES.fullmatch(p.name.removesuffix('.cred'))})
    if 'vnc-password' not in names:raise ValueError('Primary VNC credential is missing.')
    print('Migrate',len(names),'VNC credential file(s). Encrypted data is bound to this Linux host/user. Old copies in backups are unaffected.')
    if input('Type ENCRYPT to continue: ')!='ENCRYPT':return
    with tempfile.TemporaryDirectory(prefix='.sandrone-vnc-',dir=CFG.parent) as tmp:
        stage=pathlib.Path(tmp)
        for name in names:
            plain=CFG/name;sealed=CFG/(name+'.cred');has_plain=plain.exists() or plain.is_symlink();has_sealed=sealed.exists() or sealed.is_symlink()
            raw=read(plain,1024 if name=='vnc-password' else 4096) if has_plain else None
            if has_sealed:
                existing=crypt(name,read(sealed,65536),False)
                if not existing or (raw is not None and existing!=raw):raise ValueError('Existing encrypted credential differs; resolve manually: '+name)
            elif raw is not None:
                encrypted=crypt(name,raw,True)
                if not encrypted or crypt(name,encrypted,False)!=raw:raise ValueError('Encryption verification failed: '+name)
                p=stage/(name+'.cred')
                with p.open('xb') as f:f.write(encrypted);f.flush();os.fsync(f.fileno())
            else:raise ValueError('Credential disappeared: '+name)
        idle()
        # Publish all encrypted copies before removing any plaintext file. If
        # interrupted, the utility verifies and finishes a partially migrated set.
        for p in stage.iterdir():os.link(p,CFG/p.name)
        for name in names:
            if (CFG/name).exists():
                if crypt(name,read(CFG/(name+'.cred'),65536),False)!=read(CFG/name,4096):raise ValueError('Credential changed during maintenance: '+name)
                (CFG/name).unlink()
    print('VNC migration complete. Restart Sandrone and test the viewer. Retain the host/user encryption key; existing historic backups remain unchanged.')

if __name__=='__main__':
    try:main()
    except (OSError,ValueError,KeyError,subprocess.SubprocessError) as e:
        print('Migration stopped:',str(e) if isinstance(e,ValueError) else type(e).__name__,file=sys.stderr);raise SystemExit(1)
