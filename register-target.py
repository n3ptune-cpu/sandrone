#!/usr/bin/env python3
"""Guided registration of a dedicated existing Windows x64 target with NOCA v0.0.2.
Run from an interactive shell as the NOCA operator, with Sandrone stopped.
The target must already have OpenSSH and a logged-in interactive desktop.
This installs signed upstream controllers; it does not provision a VM or VNC server.
"""
import getpass, ipaddress, json, os, pathlib, re, stat, subprocess, sys
SERVICE='nsx-agent-console.service'
PRIVATE_NETS=tuple(ipaddress.ip_network(n) for n in ('10.0.0.0/8','172.16.0.0/12','192.168.0.0/16','100.64.0.0/10'))
NAME=re.compile(r'[A-Za-z0-9][A-Za-z0-9._-]{0,62}\Z')

def json_cli(*args):
    p=subprocess.run(['noca',*args],stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,timeout=60,check=True)
    return json.loads(p.stdout)

def idle():
    if os.geteuid()==0 or not sys.stdin.isatty():raise ValueError('Run interactively as the non-root NOCA operator.')
    p=subprocess.check_output(['systemctl','--user','show','-p','ActiveState','--value',SERVICE],text=True,timeout=10).strip()
    if p not in ('inactive','failed'):raise ValueError('Stop Sandrone first to prevent new tasks or scheduled dispatch.')
    ss=json_cli('-o','json','sandbox','list')['sandboxes']
    if not isinstance(ss,list) or not ss:raise ValueError('Unable to verify sandbox inventory.')
    for s in ss:
        name=s['id']
        if not re.fullmatch(r'[a-z0-9][a-z0-9-]{0,18}',name):raise ValueError('Unexpected sandbox ID.')
        tasks=json_cli('task','list',name)['tasks']
        if not isinstance(tasks,list) or any(t.get('state',t.get('status')) not in ('completed','succeeded','failed','stopped') for t in tasks):raise ValueError('Finish or stop all tasks first.')
    return json_cli('-o','json','vm','list')['vms']

def main():
    os.umask(0o077)
    vms=idle()
    ver=subprocess.check_output(['noca','version'],text=True,timeout=10)
    if not re.search(r'(?<![\d.])v?0\.0\.2(?![\d.])',ver):raise ValueError('This guide expects NOCA v0.0.2.')
    subprocess.run(['noca','credentials','doctor'],check=True,timeout=30,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
    print('Register a separate Windows x64 test VM. Do not select an existing production workstation or a target containing private accounts/data.')
    name=input('New target ID: ').strip();host=input('Windows VM private IPv4 address: ').strip();port=int(input('SSH port [22]: ').strip() or '22');user=input('Windows interactive account / SSH username: ').strip()
    if not NAME.fullmatch(name) or not user or len(user)>128 or user.startswith('-') or any(c in user for c in '\x00\r\n') or not 1<=port<=65535:raise ValueError('Invalid target name, SSH username, or port.')
    ip=ipaddress.IPv4Address(host)
    if not any(ip in n for n in PRIVATE_NETS) or ip.is_unspecified or ip.is_multicast or ip.is_loopback:raise ValueError('Use a private isolated Windows target address.')
    if any(v.get('id')==name or v.get('display_name')==name or v.get('address')==host for v in vms):raise ValueError('Target ID or address already registered. Refusing to modify existing targets.')
    print('Obtain the Windows SSH server public host key through the VM console or another trusted administrative channel, not an unverified ssh-keyscan.')
    key=pathlib.Path(input('Path to trusted SSH host public key file: ').strip()).expanduser().resolve(strict=True)
    st=key.stat()
    if not stat.S_ISREG(st.st_mode) or st.st_size>8192:raise ValueError('Invalid SSH public key file.')
    print(subprocess.check_output(['ssh-keygen','-lf',str(key)],text=True,timeout=10).strip())
    print(f'Target: {name} at {host}:{port}, interactive account {user}. This will pin the SSH host key and install the signed v0.0.2 controllers remotely using the supplied account.')
    print('Before proceeding, ensure this is the intended Windows x64 VM, the user is logged in and unlocked, and firewall rules restrict SSH and controller access to the intended operator/sandbox path.')
    if input('Type the target ID to authorize registration: ')!=name:print('Cancelled.');return
    password=getpass.getpass('SSH account password (not saved by this script): ')
    if not password or any(c in password for c in '\x00\r\n'):raise ValueError('Invalid password.')
    # No secret is placed in arguments, a shell command, or output. The NOCA
    # protected store may retain the SSH credential as part of registration.
    vms=idle()
    if any(v.get('id')==name or v.get('display_name')==name or v.get('address')==host for v in vms):raise ValueError('Target registry changed.')
    subprocess.run(['noca','vm','trust','--host',host,'--port',str(port),'--host-key-file',str(key)],timeout=30,check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
    print('Installing and registering signed NOCA controllers via SSH…',flush=True)
    try:
        p=subprocess.run(['noca','-o','json','vm','add','--kind=byovm','--name='+name,'--host='+host,'--port='+str(port),'--user='+user,'--password-stdin','--service-tag=v0.0.2'],input=password.encode()+b'\n',stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=900)
    finally:del password
    if p.returncode:raise ValueError('NOCA registration failed or is incomplete. Inspect the target and registry before retrying. No sandbox was linked by this script.')
    vms=json_cli('-o','json','vm','list')['vms'];matches=[v for v in vms if v.get('id')==name or v.get('display_name')==name]
    if len(matches)!=1 or matches[0].get('address')!=host:raise ValueError('Registration outcome could not be verified; inspect NOCA registry before retrying.')
    v=matches[0];print('Registered:',v.get('id'), 'status:',v.get('status','unknown'),'OS:',v.get('os','unknown'))
    print('Restart Sandrone, refresh Desktops, check health, then link a separate signed native sandbox. Do not link until the intended target and controller readiness have been verified.')

if __name__=='__main__':
    try:main()
    except (OSError,ValueError,KeyError,subprocess.SubprocessError) as e:
        print('Registration stopped:',str(e) if isinstance(e,ValueError) else type(e).__name__,file=sys.stderr);raise SystemExit(1)
