#!/usr/bin/env python3
"""Encrypted same-installation settings backup, run locally as the NOCA operator.

Does not back up NOCA/OpenShell state, SSH keys, router credentials, source,
remote disks or task logs. Stop Sandrone and finish all tasks first.
"""
import argparse
import base64
import datetime
import hashlib
import json
import os
import pathlib
import re
import shutil
import stat
import subprocess
import sys
import tempfile

CFG = pathlib.Path.home() / ".config/nsx-agent-console"
SERVICE = "nsx-agent-console.service"
LIMIT = 48 * 1024 * 1024
KNOWN = re.compile(r"(?:password|vnc-password(?:\.cred)?|access\.json|pocket-id\.json|delegation\.json|deployment\.env|schedules\.json|branding-icon\.png|branding-wallpaper\.jpg|desktop-[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.json(?:\.cred)?|(?:agents|archive)-[a-f0-9]{64}\.json)\Z")

def check_stopped_idle():
    if os.geteuid() == 0 or not sys.stdin.isatty():
        raise ValueError("Run in an interactive terminal as the unprivileged console operator.")
    state = subprocess.check_output(["systemctl", "--user", "show", "-p", "ActiveState", "--value", SERVICE], text=True, timeout=10).strip()
    if state not in ("inactive", "failed"):
        raise ValueError("Stop the Sandrone user service before backup or restore.")
    ss = json.loads(subprocess.check_output(["noca", "-o", "json", "sandbox", "list"], timeout=60))['sandboxes']
    if not isinstance(ss, list) or not ss:
        raise ValueError("Cannot verify sandbox inventory.")
    for sandbox in ss:
        name = sandbox.get('id', '')
        if not re.fullmatch(r'[a-z0-9][a-z0-9-]{0,18}', name):
            raise ValueError("Unexpected sandbox ID.")
        tasks = json.loads(subprocess.check_output(["noca", "task", "list", name], timeout=60))['tasks']
        if not isinstance(tasks, list) or any(t.get('state', t.get('status')) not in ('completed','succeeded','failed','stopped') for t in tasks):
            raise ValueError("Finish or stop tasks before settings maintenance.")
    if not CFG.is_dir() or CFG.is_symlink() or stat.S_IMODE(CFG.stat().st_mode) & 0o077:
        raise ValueError("The settings directory must be a private, regular directory.")
    os.environ['GPG_TTY'] = os.ttyname(sys.stdin.fileno())

def read_settings():
    data = {}
    total = 0
    for p in CFG.iterdir():
        if not KNOWN.fullmatch(p.name):
            raise ValueError("Unknown configuration entry: " + p.name + ". Back up manually before proceeding.")
        st = p.lstat()
        if not stat.S_ISREG(st.st_mode) or stat.S_IMODE(st.st_mode) != 0o600 or st.st_size > 8 * 1024 * 1024:
            raise ValueError("Unsafe or oversized configuration entry: " + p.name)
        total += st.st_size
        if total > 30 * 1024 * 1024:
            raise ValueError("Configuration exceeds backup size limit.")
        data[p.name] = p.read_bytes()
    if 'password' not in data or not ({'vnc-password','vnc-password.cred'} & data.keys()):
        raise ValueError("Missing required console credentials.")
    return data

def encode(files):
    return json.dumps({'format': 'sandrone-settings-v1','files':{name:{'data':base64.b64encode(b).decode('ascii'),'sha256':hashlib.sha256(b).hexdigest()} for name,b in files.items()}},separators=(',',':')).encode()

def decode(blob):
    if len(blob)>LIMIT:
        raise ValueError("Backup too large.")
    j=json.loads(blob)
    if j.get('format')!='sandrone-settings-v1' or not isinstance(j.get('files'),dict) or len(j['files'])>512:
        raise ValueError("Unknown backup format.")
    data={};total=0
    for name,item in j['files'].items():
        if not KNOWN.fullmatch(name):
            raise ValueError("Unexpected backup entry.")
        b=base64.b64decode(item['data'],validate=True)
        total+=len(b)
        if len(b)>8*1024*1024 or total>30*1024*1024 or hashlib.sha256(b).hexdigest()!=item['sha256']:
            raise ValueError("Invalid backup checksum or size.")
        data[name]=b
    if 'password' not in data or not ({'vnc-password','vnc-password.cred'} & data.keys()):
        raise ValueError("Missing required settings.")
    return data

def check_encrypted_entries(data):
    # systemd user credentials are bound to the local account and host.
    for name, blob in data.items():
        if not name.endswith('.cred'):
            continue
        label='sandrone-'+hashlib.sha256(name[:-5].encode()).hexdigest()
        p=subprocess.run(['/usr/bin/systemd-creds','--user','decrypt','--name='+label,'-','-'],input=blob,stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,timeout=10,check=True)
        if not p.stdout or len(p.stdout)>4096:
            raise ValueError('Encrypted credential unavailable: '+name)

def create(dest):
    if dest.exists() or dest.is_symlink():
        raise ValueError("Destination already exists.")
    if not dest.parent.is_dir():
        raise ValueError("Destination directory does not exist.")
    data=read_settings();check_encrypted_entries(data);blob=encode(data)
    with tempfile.TemporaryDirectory(prefix='.sandrone-backup-',dir=dest.parent) as tmp:
        out=pathlib.Path(tmp)/'encrypted.gpg'
        subprocess.run(['gpg','--no-symkey-cache','--symmetric','--cipher-algo','AES256','--output',str(out)],input=blob,check=True)
        out.chmod(0o600)
        os.link(out,dest)
    print('Encrypted settings backup created:',dest)
    print('Keep the passphrase separately. This does not contain NOCA task history or upstream router credentials.')

def restore(src):
    current=read_settings()
    if not src.is_file() or src.stat().st_size>LIMIT+1024*1024:
        raise ValueError("Backup missing or oversized.")
    p=subprocess.run(['gpg','--no-symkey-cache','--max-output',str(LIMIT),'--decrypt',str(src)],stdout=subprocess.PIPE,check=True)
    data=decode(p.stdout)
    check_encrypted_entries(data)
    if data.get('deployment.env')!=current.get('deployment.env'):
        raise ValueError("Deployment settings differ; automated cross-host restore is refused.")
    if 'schedules.json' in data:
        schedules=json.loads(data['schedules.json'])
        if not isinstance(schedules,list) or len(schedules)>50:
            raise ValueError("Invalid schedule store.")
        for s in schedules:
            s['enabled']=False
            if s.get('last_outcome')=='dispatching':s['last_outcome']='dispatch outcome unconfirmed'
        data['schedules.json']=json.dumps(schedules).encode()
    print('Restore',len(data),'settings files; schedules will remain disabled. Current settings will be retained privately.')
    if input('Type RESTORE to continue: ')!='RESTORE':
        print('Cancelled.');return
    check_stopped_idle()
    stage=pathlib.Path(tempfile.mkdtemp(prefix='.sandrone-restore-',dir=CFG.parent));stage.chmod(0o700)
    previous=pathlib.Path(tempfile.mkdtemp(prefix='sandrone-settings-previous-',dir=CFG.parent));previous.chmod(0o700)
    try:
        for name,b in data.items():
            p=stage/name
            with p.open('xb') as f:
                os.fchmod(f.fileno(),0o600);f.write(b);f.flush();os.fsync(f.fileno())
        CFG.rename(previous/'config')
        try:stage.rename(CFG)
        except BaseException:
            (previous/'config').rename(CFG);raise
    finally:
        if stage.exists():shutil.rmtree(stage)
    print('Restored settings. Previous private settings:',previous/'config')
    print('Start Sandrone, verify sign-in and VNC, and review schedules before enabling them.')

def main():
    os.umask(0o077)
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action',choices=['create','restore']);parser.add_argument('file',type=pathlib.Path);args=parser.parse_args()
    try:
        check_stopped_idle()
        if not shutil.which('gpg'):raise ValueError('GnuPG is required.')
        path=args.file.expanduser().absolute()
        (create if args.action=='create' else restore)(path)
    except (ValueError,OSError,subprocess.SubprocessError,KeyError,TypeError) as e:
        # Never print subprocess stdin or decrypted settings.
        print('Settings maintenance failed:',type(e).__name__ if not isinstance(e,(ValueError,OSError)) else str(e),file=sys.stderr)
        return 1
    return 0
if __name__=='__main__':raise SystemExit(main())
