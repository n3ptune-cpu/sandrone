#!/usr/bin/env python3
"""Verify signed releases before explicit operator-approved installation."""
import argparse
import hashlib
import json
import os
import pathlib
import re
import stat
import subprocess
import tempfile
import urllib.request
import urllib.parse

VERSION_RE = re.compile(r'v(0|[1-9]\d{0,3})\.(0|[1-9]\d{0,3})\.(0|[1-9]\d{0,3})(?:-dev\.(0|[1-9]\d{0,5}))?\Z')
REPO_RE = re.compile(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,99}/[A-Za-z0-9][A-Za-z0-9_.-]{0,99}\Z')
MAX_SCRIPT = 16 * 1024 * 1024
ROOT = pathlib.Path(__file__).resolve().parent

def version_key(v):
    m = VERSION_RE.fullmatch(v) if isinstance(v, str) else None
    if not m:
        raise ValueError('Invalid release version')
    a, b, c, dev = m.groups()
    return (int(a), int(b), int(c), dev is None, int(dev or 0))

def channel_ok(v, channel):
    version_key(v)
    return channel == 'development' or '-dev.' not in v

def regular(path, limit):
    st = path.lstat()
    if not stat.S_ISREG(st.st_mode) or not 0 < st.st_size <= limit:
        raise ValueError(f'Invalid regular file: {path.name}')
    return st

def trusted_key(path):
    st = regular(path, 16384)
    if st.st_uid not in (os.getuid(), 0) or st.st_mode & 0o022:
        raise ValueError('Pinned public key must be owned by operator/root and not group/world writable')
    return path

def verify_manifest(directory, key, current, channel):
    manifest, sig = directory / 'manifest.json', directory / 'manifest.sig'
    regular(manifest, 8192)
    if regular(sig, 128).st_size != 64:
        raise ValueError('Expected raw Ed25519 signature')
    result = subprocess.run(['openssl', 'pkeyutl', '-verify', '-pubin', '-inkey', str(trusted_key(key)), '-rawin', '-in', str(manifest), '-sigfile', str(sig)], capture_output=True, timeout=15)
    if result.returncode:
        raise ValueError('Release signature did not verify; refusing update')
    data = json.loads(manifest.read_bytes())
    if not isinstance(data, dict) or set(data) != {'schema', 'from_version', 'version', 'artifact', 'sha256', 'size'} or type(data['schema']) != int or data['schema'] != 1:
        raise ValueError('Unsupported manifest schema')
    v = data['version']
    if not channel_ok(v, channel) or version_key(v) <= version_key(current):
        raise ValueError('Version is not a newer release on the selected channel')
    if data['from_version'] != current:
        raise ValueError(f"This release requires {data['from_version']}; installed version is {current}. Install a compatible intermediate release first.")
    if data['artifact'] != f'sandrone-{v}-upgrade.sh' or not isinstance(data['sha256'], str) or not re.fullmatch(r'[0-9a-f]{64}', data['sha256']) or type(data['size']) != int or not 0 < data['size'] <= MAX_SCRIPT:
        raise ValueError('Invalid signed artifact metadata')
    return data

def verify_artifact(directory, data):
    p = directory / data['artifact']
    if regular(p, MAX_SCRIPT).st_size != data['size'] or hashlib.sha256(p.read_bytes()).hexdigest() != data['sha256']:
        raise ValueError('Installer size or digest mismatch; refusing update')
    return p

def copy_asset(source, dest, limit):
    regular(source, limit)
    with source.open('rb') as f, dest.open('xb') as out:
        data = f.read(limit + 1)
        if not 0 < len(data) <= limit:
            raise ValueError('Asset exceeds size limit or is empty')
        out.write(data)
    dest.chmod(0o600)

class GitHubRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        check_url(newurl)
        return super().redirect_request(req, fp, code, msg, headers, newurl)

def check_url(url):
    u = urllib.parse.urlsplit(url)
    if (u.scheme != 'https' or u.username or u.password or u.port not in (None, 443)
            or u.hostname not in ('api.github.com', 'github.com', 'release-assets.githubusercontent.com', 'objects.githubusercontent.com')):
        raise ValueError('Unexpected release download destination')

def download(url, limit):
    check_url(url)
    req = urllib.request.Request(url, headers={'User-Agent':'Sandrone-release-updater/1', 'Accept':'application/octet-stream' if 'github.com/' in url and '/download/' in url else 'application/json'})
    with urllib.request.build_opener(GitHubRedirect()).open(req, timeout=30) as r:
        check_url(r.geturl())
        data = r.read(limit + 1)
    if not 0 < len(data) <= limit:
        raise ValueError('Release asset exceeds size limit or is empty')
    return data

def latest_tag(repo, current, channel):
    raw = download('https://api.github.com/repos/'+repo+'/releases?per_page=50', 4*1024*1024)
    candidates = []
    for r in json.loads(raw):
        v = r.get('tag_name', '')
        if r.get('draft') or (channel == 'stable' and r.get('prerelease')) or not isinstance(v,str) or not VERSION_RE.fullmatch(v):
            continue
        if channel_ok(v, channel) and version_key(v) > version_key(current):
            candidates.append(v)
    if not candidates:
        raise ValueError('No newer release found on this channel')
    return max(candidates, key=version_key)

def fetch(repo, tag, directory, asset, limit):
    if not REPO_RE.fullmatch(repo):
        raise ValueError('Invalid GitHub repository')
    version_key(tag)
    if asset not in ('manifest.json','manifest.sig',f'sandrone-{tag}-upgrade.sh'):
        raise ValueError('Invalid release asset name')
    data = download(f'https://github.com/{repo}/releases/download/{tag}/{asset}', limit)
    p = directory / asset
    with p.open('xb') as f:
        f.write(data)
    p.chmod(0o600)

def main():
    os.umask(0o077)
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('action', choices=['check', 'apply'])
    source = p.add_mutually_exclusive_group(required=True)
    source.add_argument('--directory', type=pathlib.Path, help='Local release folder with signed manifest and installer')
    source.add_argument('--repo', help='Public GitHub owner/repository; no GitHub login needed')
    p.add_argument('--tag', help='Exact release tag; required for remote apply')
    p.add_argument('--channel', choices=['stable', 'development'], default='stable')
    p.add_argument('--key', type=pathlib.Path, default=pathlib.Path.home()/'.config/nsx-agent-console/release-signing.pub')
    a = p.parse_args()
    if os.geteuid() == 0:
        raise SystemExit('Run as the unprivileged Sandrone operator')
    current = (ROOT / 'VERSION').read_text().strip()
    version_key(current)
    if a.repo and not REPO_RE.fullmatch(a.repo):
        raise ValueError('Invalid GitHub repository')
    if a.tag:
        version_key(a.tag)
    if a.repo and a.action == 'apply' and not a.tag:
        raise ValueError('Apply requires an exact --tag from the check result')
    if a.directory and a.tag:
        raise ValueError('--tag is for GitHub releases only')
    trusted_key(a.key)
    with tempfile.TemporaryDirectory(prefix='sandrone-update-') as tmp:
        d = pathlib.Path(tmp)
        tag = a.tag
        if a.repo:
            tag = tag or latest_tag(a.repo, current, a.channel)
            for name, lim in [('manifest.json',8192),('manifest.sig',128)]:
                fetch(a.repo, tag, d, name, lim)
        else:
            for name, lim in [('manifest.json',8192),('manifest.sig',128)]:
                copy_asset(a.directory / name, d / name, lim)
        m = verify_manifest(d, a.key, current, a.channel)
        if tag and tag != m['version']:
            raise ValueError('Signed manifest version does not match release tag')
        if a.repo:
            fetch(a.repo, tag, d, m['artifact'], MAX_SCRIPT)
        else:
            copy_asset(a.directory / m['artifact'], d / m['artifact'], MAX_SCRIPT)
        installer = verify_artifact(d, m)
        print(f"Verified signed release: {current} → {m['version']}; {m['size']} bytes")
        print('SHA256:', m['sha256'])
        if a.action == 'check':
            return
        if input(f"Type {m['version']} to install: ").strip() != m['version']:
            raise SystemExit('Cancelled')
        if (ROOT / 'VERSION').read_text().strip() != current:
            raise ValueError('Installed version changed during review')
        verify_artifact(d, verify_manifest(d, a.key, current, a.channel))
        subprocess.run(['bash', str(installer)], check=True)

if __name__ == '__main__':
    try:
        main()
    except (ValueError, OSError, subprocess.SubprocessError) as e:
        raise SystemExit(str(e))
