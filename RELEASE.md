# Release engineering

The repository is intended to contain source only, not operator secrets, NOCA runtime data, credentials, backups or task history. A source archive from this project contains the Sandrone application code, not a fully provisioned NOCA/OpenShell operator.

## Build and installation

Use the pinned NOCA v0.0.2 source checkout and the compatible Go toolchain; the fresh installation wizard (`install.sh`) copies the upstream noVNC bundle and checksum material, resolves Go dependencies with the public checksum database, runs tests and builds. Existing NSX deployments use the version-specific upgrade installer. The upgrade refuses unexpected source modifications and active tasks, retains the existing noVNC directory and dependency lock, runs tests before replacement, and preserves the previous source and binary for rollback. Stop Sandrone before manual configuration maintenance. Review the current installation paths in the README.

## GitHub

The included `.github/workflows/ci.yml` defines Linux amd64/arm64 builds, tests using actual Go dependencies, and downloadable binary artifacts with checksums. The workflow has not yet been executed on GitHub. It does not publish releases or modify remote hosts automatically.

Create a repository named `Sandrone` under the desired GitHub owner. Start private while reviewing the source, particularly historical README examples and infrastructure defaults. Use a fresh clone/extracted source archive for the first commit; do not add `~/.config/nsx-agent-console`, `~/.noca`, home-directory backups, SSH keys, model secrets or task histories. The extracted archive does not contain those files. Review any copied upstream noVNC licensing notices before redistributing. Publish only after reviewing license and dependency obligations and passing CI/live tests.

Example from a machine that has authenticated GitHub CLI access:

```bash
cd Sandrone
git init -b main
git add .
git diff --cached --stat
git commit -m 'Initial Sandrone source import (v0.8.0)'
gh repo create Sandrone --private --source=. --remote=origin --push
```

If a repository already exists, use its confirmed URL and check its history before pushing. Avoid force-pushing. No repository was created by this release package.

## Signed release tooling (v0.9 development)

The public repository is now at https://github.com/n3ptune-cpu/sandrone. CI has passed the v0.8 source baseline. New development happens on the develop branch.

The updater only runs as the non-root operator. It checks a locally pinned Ed25519 public key, signed metadata, exact current version, release channel, and installer digest and size before asking for the exact release version as confirmation. It does not execute downloaded checksums, unsigned scripts or arbitrary URLs. The GitHub download mode uses public HTTPS endpoints without gh authentication; local release folders are also supported.

Generate a maintainer key offline, outside the repository, using OpenSSL genpkey -algorithm ED25519. Protect the private key with restrictive permissions and never place it on the operator or in source control. Export its public half with openssl pkey -pubout, verify the key fingerprint over a trusted channel, and install only that public key as ~/.config/nsx-agent-console/release-signing.pub. The sign_release.py tool accepts --from-version, --version, --key, and --installer and emits manifest.json plus manifest.sig. Release assets must include the exact installer, manifest and signature. For GitHub use python3 release_update.py check --repo n3ptune-cpu/sandrone, and then apply --repo n3ptune-cpu/sandrone --tag <verified-tag>. Use --channel development only to opt into development versions.

No actual signing key, signed release or compatible generic rollback installer has been published yet. Do not use the updater on an older deployment without an installed VERSION marker. Installer rollback/idle safeguards remain the installer author's responsibility; the updater is not an unattended service or a browser-controlled remote code execution endpoint.

## Not yet implemented

A full Docker deployment cannot simply mount the host Docker socket and reuse the operator's systemd credentials. The native deployment is intentionally preserved while the operator service boundary is designed. Full direct OpenWebUI approvals, arbitrary sandbox-to-operator artifact downloads, native task-store deletion and live Windows/macOS target testing remain outstanding. Sandrone is still in development, not a stable v1.0 release.

## Docker-based builds (experimental)

Build a Linux binary in a container without copying any operator configuration or mounting host credentials. From a clean checkout: `docker buildx build -f Dockerfile.build --platform linux/amd64 --output type=local,dest=dist .` (or `linux/arm64`). The export contains the binary, VERSION and SHA256SUMS. The image is a build/export target, not a runnable Sandrone service. Use native installation for deployment. No host Docker socket, NOCA operator home, systemd credential store or target SSH keys are passed into the resulting build environment. The build downloads the pinned upstream noVNC source and Go dependencies and runs Go tests before compiling. Review licensing and redistribution notices before publishing binary packages.
