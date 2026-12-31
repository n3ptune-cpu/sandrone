#!/usr/bin/env bash
# Fresh installation of the Sandrone application onto an existing NOCA operator.
set -euo pipefail
umask 077
if [ "$(id -u)" = 0 ] || [ ! -t 0 ]; then echo 'Run interactively as the unprivileged NOCA operator.' >&2; exit 1; fi
export PATH="$HOME/.local/opt/go1.26.12/bin:$HOME/.local/bin:$PATH"
export GOTOOLCHAIN=local GOMAXPROCS=2 GOMEMLIMIT=768MiB CGO_ENABLED=0
command -v go gofmt python3 noca git systemctl >/dev/null
ROOT=$(cd -- "$(dirname -- "$0")" && pwd)
DEST="$HOME/src/Sandrone"; CFG="$HOME/.config/nsx-agent-console"; BIN="$HOME/.local/bin/nsx-agent-console"; SERVICE="$HOME/.config/systemd/user/nsx-agent-console.service"
for path in "$DEST" "$CFG" "$BIN" "$SERVICE"; do if [ -e "$path" ] || [ -L "$path" ]; then echo "Existing installation or path: $path. Use the upgrade installer instead." >&2; exit 1; fi; done
systemctl --user show-environment >/dev/null
read -r -p 'NOCA v0.0.2 source checkout path: ' UPSTREAM
UPSTREAM=$(realpath -- "$UPSTREAM")
[ "$(git -C "$UPSTREAM" rev-parse HEAD)" = 0807956d52a0da2664259973ceb5d1e9122dd00f ] || { echo 'Expected the pinned NOCA v0.0.2 checkout.' >&2; exit 1; }
[ -f "$UPSTREAM/internal/vmdashboard/assets/vendor/novnc/core/rfb.js" ]
[ -f "$UPSTREAM/go.sum" ]
mkdir -p "$HOME/src" "$HOME/.local/bin" "$HOME/.config/systemd/user"
WORK=$(mktemp -d "$HOME/src/.sandrone-install.XXXXXX"); trap 'rm -rf -- "$WORK"' EXIT
export WORK ROOT
python3 - 3<&0 <<'PY'
import ipaddress, json, os, pathlib, re, secrets, subprocess, getpass, shlex, sys
sys.stdin=os.fdopen(3)
w=pathlib.Path(os.environ['WORK']); cfg=w/'config';cfg.mkdir(mode=0o700)
ss=json.loads(subprocess.check_output(['noca','-o','json','sandbox','list'],timeout=60))['sandboxes']
choices=[]
for s in ss:
 if s.get('state')=='ready' and s.get('interface')=='regular' and s.get('agent_runtime')=='native' and not s.get('image_verification_skipped') and s.get('linked_vm'):
  choices.append(s);print(s['id'],'→',s['linked_vm'])
if not choices: raise SystemExit('Create and link an existing native NOCA sandbox before installing.')
name=input('Primary sandbox ID: ').strip(); s=next((x for x in choices if x['id']==name),None)
if not s or not re.fullmatch(r'[a-z0-9][a-z0-9-]{0,18}',name) or not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9._-]{0,127}',s['linked_vm']):raise SystemExit('Invalid pair.')
for x in ss:
 if x.get('state')!='ready' or x.get('interface')!='regular' or x.get('agent_runtime')!='native' or x.get('image_verification_skipped'):raise SystemExit('Unsupported sandbox inventory.')
 tasks=json.loads(subprocess.check_output(['noca','task','list',x['id']],timeout=60))['tasks']
 if any(t.get('state',t.get('status')) not in ('completed','succeeded','failed','stopped') for t in tasks):raise SystemExit('Stop or finish active tasks before installing.')
host=input('Public HTTPS hostname (no scheme): ').strip().lower()
if not re.fullmatch(r'[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?',host) or '..' in host:raise SystemExit('Invalid hostname.')
listen=input('HTTP listen IPv4 address [127.0.0.1]: ').strip() or '127.0.0.1'
proxy=input('Trusted reverse-proxy source IPv4 [127.0.0.1]: ').strip() or '127.0.0.1'
controller=input('Primary controller IPv4 address: ').strip()
for v in [listen,proxy,controller]:
 if ipaddress.IPv4Address(v).is_unspecified:raise SystemExit('Wildcard addresses are not supported.')
port=int(input('HTTP port [17890]: ').strip() or '17890')
if not 1024<=port<=65535:raise SystemExit('Invalid port.')
label=input('Deployment label [Local]: ').strip() or 'Local'
if not re.fullmatch(r'[A-Za-z0-9._-]{1,80}',label):raise SystemExit('Use a simple deployment label.')
print('The primary VNC tunnel must already listen on 127.0.0.1:15941 and terminate at the selected target.')
passwd=getpass.getpass('Existing primary VNC password: ')
if not passwd or len(passwd.encode())>1024 or any(c in passwd for c in '\x00\r\n'):raise SystemExit('Invalid password.')
values={'SANDRONE_LISTEN':f'{listen}:{port}','SANDRONE_PUBLIC_HOST':host,'SANDRONE_TRUSTED_PROXY':proxy,'SANDRONE_PRIMARY_SANDBOX':name,'SANDRONE_PRIMARY_VM':s['linked_vm'],'SANDRONE_CONTROLLER_HOST':controller,'SANDRONE_LABEL':label}
(cfg/'deployment.env').write_text(''.join(f'{k}={v}\n' for k,v in values.items())); (cfg/'password').write_text(secrets.token_hex(32)+'\n'); (cfg/'vnc-password').write_text(passwd+'\n')
for p in cfg.iterdir():p.chmod(0o600)
print('Sandrone origin:', 'https://'+host);print('Configure the reverse proxy and restrict the listener to the proxy before exposing the service.')
PY
STAGE="$WORK/source"; mkdir "$STAGE"
# Copy only release files, not user configuration or secrets.
cp "$ROOT"/*.go "$ROOT"/go.mod "$ROOT"/VERSION "$ROOT"/UPGRADE_FROM "$ROOT"/README.md "$ROOT"/TARGETS.md "$ROOT"/RELEASE.md "$ROOT"/windows-readiness.ps1 "$ROOT"/install.sh "$ROOT"/Dockerfile.build "$ROOT"/.dockerignore "$ROOT"/nginx-example.conf "$ROOT"/*.py "$ROOT"/.gitignore "$STAGE/"
cp -a "$ROOT/web" "$STAGE/"
if [ -d "$ROOT/.github" ]; then cp -a "$ROOT/.github" "$STAGE/"; fi
cp -a "$UPSTREAM/internal/vmdashboard/assets/vendor/novnc" "$STAGE/web/"
cd "$STAGE"
NET_VERSION=$(awk '$1=="golang.org/x/net" {print $2; exit}' "$UPSTREAM/go.mod"); [ -n "$NET_VERSION" ]
EXISTING_NET_VERSION=$(awk '$1=="golang.org/x/net" {print $2; exit}' go.mod)
if [ -n "$EXISTING_NET_VERSION" ]; then
 [ "$EXISTING_NET_VERSION" = "$NET_VERSION" ] || { echo "Release and NOCA x/net versions differ: $EXISTING_NET_VERSION / $NET_VERSION" >&2; exit 1; }
else
 printf '\nrequire golang.org/x/net %s // indirect\n' "$NET_VERSION" >> go.mod
fi
cp "$UPSTREAM/go.sum" go.sum
# Verify exact direct versions via public checksum database; resolve transitive dependencies.
GOPROXY=https://proxy.golang.org GOSUMDB=sum.golang.org GOPRIVATE= GONOSUMDB= GONOPROXY= GOINSECURE= go mod tidy
GOPROXY=off go test -mod=readonly -p 1 ./...
GOPROXY=off go build -mod=readonly -p 1 -trimpath -o "$WORK/new-binary" .
CONSOLE_SECRET_FILE="$WORK/config/password" "$WORK/new-binary" --check-vnc
read -r -p 'Install application and start a user service? [y/N]: ' ANSWER
[ "$ANSWER" = y ] || { echo 'Cancelled.'; exit 0; }
# Do not configure firewall, proxy, DNS, or external access automatically.
if [ -e "$DEST" ] || [ -e "$CFG" ] || [ -e "$BIN" ] || [ -e "$SERVICE" ]; then echo 'Install path now exists; aborting.'; exit 1; fi
mv "$STAGE" "$DEST"; mv "$WORK/config" "$CFG"; install -m 700 "$WORK/new-binary" "$BIN"
cat > "$SERVICE" <<'UNIT'
[Unit]
Description=Sandrone agent console
After=network-online.target
[Service]
Type=simple
Environment=PATH=%h/.local/bin:%h/.local/opt/go1.26.12/bin:/usr/local/bin:/usr/bin:/bin
Environment=CONSOLE_SECRET_FILE=%h/.config/nsx-agent-console/password
EnvironmentFile=%h/.config/nsx-agent-console/deployment.env
ExecStart=%h/.local/bin/nsx-agent-console
Restart=on-failure
RestartSec=3
UMask=0077
[Install]
WantedBy=default.target
UNIT
systemctl --user daemon-reload
if ! systemctl --user start nsx-agent-console.service || ! sleep 2 || ! systemctl --user is-active --quiet nsx-agent-console.service; then
 systemctl --user stop nsx-agent-console.service || true
 echo 'Service failed to start. Source and private configuration remain available for diagnosis.' >&2; exit 1
fi
systemctl --user enable nsx-agent-console.service
printf '\nSandrone installed. Local recovery password (store securely):\n'; cat "$CFG/password"
printf '\nSet up HTTPS using nginx-example.conf, and optionally run python3 %s/configure-pocket-id.py.\n' "$DEST"

if read -r -p 'Register the Sandrone image tool in NOCA and sync the idle primary sandbox? [y/N]: ' IMAGES && [[ "$IMAGES" =~ ^[Yy]$ ]]; then
 target=$(sed -n 's/^SANDRONE_PRIMARY_SANDBOX=//p' "$CFG/deployment.env")
 python3 "$DEST/setup_images.py" "$target" || echo 'Application installed. Image setup incomplete. See README.md.' >&2
fi
