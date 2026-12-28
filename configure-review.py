#!/usr/bin/env python3
"""Opt-in credential for a trusted private OpenWebUI instance. Never grant this to a model."""
import hashlib, json, os, pathlib, re, secrets, sys, tempfile
if os.geteuid()==0 or not sys.stdin.isatty():
    raise SystemExit('Run interactively as the unprivileged Sandrone service account.')
root=pathlib.Path(os.environ.get('CONSOLE_SECRET_FILE',str(pathlib.Path.home()/'.config/nsx-agent-console/password'))).parent
p=root/'review.json'
if sys.argv[1:]==['--revoke']:
    if input('Revoke the OpenWebUI review credential? [y/N]: ').lower()=='y':
        p.unlink(missing_ok=True)
        print('Revoked.')
    raise SystemExit(0)
if len(sys.argv)!=1:
    raise SystemExit('Usage: configure-review.py [--revoke]')
dpath=root/'delegation.json'
if dpath.is_symlink() or not dpath.is_file() or dpath.stat().st_mode & 0o077:
    raise SystemExit('Configure the private delegation credential first.')
d=json.loads(dpath.read_text())
if not re.fullmatch(r'[0-9a-f]{64}',d.get('sha256','')):
    raise SystemExit('Invalid delegation credential.')
print('Workspace:',d['sandbox'],'→',d['vm'])
print('Anyone holding this review token can decide ordinary approvals for delegated tasks in this workspace. Only install it in a trusted, private OpenWebUI tool. Never place it in a prompt.')
if input('Enable separate review access? [y/N]: ').lower()!='y':
    raise SystemExit('Cancelled.')
token=secrets.token_hex(32)
fd,tmp=tempfile.mkstemp(prefix='.review-',dir=root)
try:
    with os.fdopen(fd,'w') as f:
        json.dump(dict(sha256=hashlib.sha256(token.encode()).hexdigest(),delegation_sha256=d['sha256']),f)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp,p)
finally:
    pathlib.Path(tmp).unlink(missing_ok=True)
print('Review token (shown once; keep private):\n'+token+'\nConfigure SANDRONE_REVIEW_TOKEN in the private tool. No restart needed. Rotating delegation also revokes this credential.')
