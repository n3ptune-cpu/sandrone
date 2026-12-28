#!/usr/bin/env python3
"""Create or revoke a dedicated integration credential, never the console password."""
import hashlib,json,os,pathlib,re,secrets,subprocess,sys,tempfile
if os.geteuid()==0 or not sys.stdin.isatty():raise SystemExit('Run interactively as the unprivileged Sandrone service account.')
root=pathlib.Path(os.environ.get('CONSOLE_SECRET_FILE',str(pathlib.Path.home()/'.config/nsx-agent-console/password'))).parent
if not (root/'password').is_file():raise SystemExit('Console configuration not found.')
p=root/'delegation.json'
if len(sys.argv)==2 and sys.argv[1]=='--revoke':
 if input('Revoke the integration token? Existing tasks are retained. [y/N]: ').lower()=='y':p.unlink(missing_ok=True);print('Revoked.')
 raise SystemExit(0)
if len(sys.argv)!=1:raise SystemExit('Usage: configure-delegation.py [--revoke]')
os.environ['PATH']=str(pathlib.Path.home()/'.local/bin')+':'+os.environ.get('PATH','')
ss=json.loads(subprocess.check_output(['noca','-o','json','sandbox','list'],timeout=60))['sandboxes'];options=[s for s in ss if s.get('state')=='ready' and s.get('interface')=='regular' and s.get('agent_runtime')=='native' and not s.get('image_verification_skipped') and s.get('linked_vm')]
for s in options:print(s['id'],'→',s['linked_vm'])
if not options:raise SystemExit('No supported linked workspace.')
name=input('Sandbox ID to allow: ').strip();s=next((x for x in options if x['id']==name),None)
if not s or not re.fullmatch(r'[a-z0-9][a-z0-9-]{0,18}',name):raise SystemExit('Invalid sandbox.')
if input('Allow this integration to submit manually approved tasks and read delegated results? This replaces any previous integration key. [y/N]: ').lower()!='y':raise SystemExit('Cancelled.')
token=secrets.token_hex(32);fd,tmp=tempfile.mkstemp(prefix='.delegate-',dir=root)
try:
 with os.fdopen(fd,'w') as f:json.dump(dict(sha256=hashlib.sha256(token.encode()).hexdigest(),sandbox=name,vm=s['linked_vm']),f);f.flush();os.fsync(f.fileno())
 os.replace(tmp,p)
finally:pathlib.Path(tmp).unlink(missing_ok=True)
print('Integration token (shown once; keep private):\n'+token+'\nNo service restart needed. Use it in OpenWebUI tool settings. Revoke with --revoke.')
