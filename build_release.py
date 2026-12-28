#!/usr/bin/env python3
"""Create a self-contained, unsigned source upgrade installer from a clean Git commit."""
import argparse, base64, io, pathlib, subprocess, tarfile, textwrap
from release_update import version_key, MAX_SCRIPT

ROOT=pathlib.Path(__file__).resolve().parent
def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--output-dir',type=pathlib.Path,required=True)
    a=p.parse_args()
    if subprocess.check_output(['git','status','--porcelain','--untracked-files=no'],cwd=ROOT).strip():
        raise SystemExit('Commit all tracked changes before packaging')
    version=(ROOT/'VERSION').read_text().strip()
    previous=(ROOT/'UPGRADE_FROM').read_text().strip()
    if version_key(version)<=version_key(previous):
        raise SystemExit('Release must increase its source version')
    commit=subprocess.check_output(['git','rev-parse','HEAD'],cwd=ROOT,text=True).strip()
    data=subprocess.check_output(['git','archive','--format=tar.gz','HEAD'],cwd=ROOT)
    with tarfile.open(fileobj=io.BytesIO(data),mode='r:gz') as t:
        if any(not (m.isfile() or m.isdir()) or pathlib.PurePosixPath(m.name).is_absolute() or '..' in pathlib.PurePosixPath(m.name).parts for m in t.getmembers()):
            raise SystemExit('Unexpected archive entry')
    payload='\n'.join(textwrap.wrap(base64.b64encode(data).decode(),100))
    script=f'''#!/usr/bin/env bash
# Sandrone {version}; upgrade from {previous}; source commit {commit}
set -euo pipefail
umask 077
WORK=$(mktemp -d)
trap 'rm -rf -- "$WORK"' EXIT
base64 -d > "$WORK/source.tar.gz" <<'SANDRONE_SOURCE'
{payload}
SANDRONE_SOURCE
mkdir "$WORK/source"
python3 - "$WORK/source.tar.gz" "$WORK/source" <<'PY'
import sys, tarfile
with tarfile.open(sys.argv[1],"r:gz") as t:
    t.extractall(sys.argv[2], filter="data")
PY
python3 "$WORK/source/upgrade.py" "$@"
'''
    if len(script.encode())>MAX_SCRIPT:
        raise SystemExit('Installer exceeds supported size limit')
    a.output_dir.mkdir(parents=True,exist_ok=True)
    output=a.output_dir/f'sandrone-{version}-upgrade.sh'
    with output.open('x') as f:
        f.write(script)
    output.chmod(0o755)
    print(output)
if __name__=='__main__':
    main()
