#!/usr/bin/env python3
"""Maintainer-only offline signing. Never copy the private key to the operator or repository."""
import argparse, hashlib, json, os, pathlib, subprocess
from release_update import version_key, regular, MAX_SCRIPT

def main():
    os.umask(0o077)
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--from-version',required=True)
    p.add_argument('--version',required=True)
    p.add_argument('--key',required=True,type=pathlib.Path)
    p.add_argument('--installer',required=True,type=pathlib.Path)
    a=p.parse_args()
    if version_key(a.version)<=version_key(a.from_version):
        raise SystemExit('Version must increase')
    if a.installer.name!=f'sandrone-{a.version}-upgrade.sh':
        raise SystemExit('Installer filename does not match release version')
    if regular(a.key,16384).st_mode & 0o077:
        raise SystemExit('Private key must not be readable by group or others')
    s=regular(a.installer,MAX_SCRIPT)
    d=a.installer.parent
    m=d/'manifest.json'
    sig=d/'manifest.sig'
    if m.exists() or sig.exists():
        raise SystemExit('Manifest or signature already exists; use a clean release directory')
    with m.open('x') as f:
        json.dump(dict(schema=1,from_version=a.from_version,version=a.version,artifact=a.installer.name,sha256=hashlib.sha256(a.installer.read_bytes()).hexdigest(),size=s.st_size),f,sort_keys=True)
        f.write('\n')
    try:
        subprocess.run(['openssl','pkeyutl','-sign','-inkey',str(a.key),'-rawin','-in',str(m),'-out',str(sig)],check=True,timeout=15)
        if regular(sig,128).st_size!=64:
            raise ValueError('Expected Ed25519 key')
    except Exception:
        m.unlink(missing_ok=True)
        sig.unlink(missing_ok=True)
        raise
    print('Signed release manifest created. Publish manifest.json, manifest.sig and the installer together.')

if __name__ == '__main__':
    main()
