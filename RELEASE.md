# Release engineering

The repository is intended to contain source only, not operator secrets, NOCA runtime data, credentials, backups or task history. A source archive from this project contains the Sandrone application code, not a fully provisioned NOCA/OpenShell operator.

## Build and installation

Use the pinned NOCA v0.0.2 source checkout and the compatible Go toolchain; the fresh installation wizard (`install.sh`) copies the upstream noVNC bundle and checksum material, resolves Go dependencies with the public checksum database, runs tests and builds. Existing NSX deployments use the version-specific upgrade installer. The v0.9 migration verifies the installed source version, deployment settings, dependency lock, idle task lists and disabled schedules, retains the existing noVNC directory, runs tests before replacement, and preserves the previous source and binary for rollback. Stop Sandrone before manual configuration maintenance. Review the current installation paths in the README.

## GitHub

The repository is public at https://github.com/n3ptune-cpu/sandrone. Keep `main` on the v0.8.0 baseline and use `develop` for the v0.9 development checkpoint. GitHub Actions has passed Linux amd64/arm64 builds, tests using actual Go dependencies, migration packaging and the Docker build/export job. See the [README status](README.md#current-project-status) for the exact tested commit and remaining deployment checks.

Do not commit operator configuration, credentials, NOCA runtime data, task histories, backups or SSH keys. Review upstream noVNC licensing and dependency redistribution obligations before publishing binary packages. CI produces downloadable artifacts but does not publish releases or modify remote hosts automatically.

## Signed release tooling (v0.9 development)

The public repository is now at https://github.com/n3ptune-cpu/sandrone. CI has passed the v0.8 source baseline. New development happens on the develop branch.

The updater only runs as the non-root operator. It checks a locally pinned Ed25519 public key, signed metadata, exact current version, release channel, and installer digest and size before asking for the exact release version as confirmation. It does not execute downloaded checksums, unsigned scripts or arbitrary URLs. The GitHub download mode uses public HTTPS endpoints without gh authentication; local release folders are also supported.

Generate a maintainer key offline, outside the repository, using OpenSSL genpkey -algorithm ED25519. Protect the private key with restrictive permissions and never place it on the operator or in source control. Export its public half with openssl pkey -pubout, verify the key fingerprint over a trusted channel, and install only that public key as ~/.config/nsx-agent-console/release-signing.pub. The sign_release.py tool accepts --from-version, --version, --key, and --installer and emits manifest.json plus manifest.sig. Release assets must include the exact installer, manifest and signature. For GitHub use python3 release_update.py check --repo n3ptune-cpu/sandrone, and then apply --repo n3ptune-cpu/sandrone --tag <verified-tag>. Use --channel development only to opt into development versions.

No maintainer signing key or signed GitHub release has been published yet. The commit-pinned migration installer is available and has been exercised on an existing Linux deployment. Do not use the updater on an older deployment without an installed VERSION marker. Installer rollback/idle safeguards remain the installer author's responsibility; the updater is not an unattended service or a browser-controlled remote code execution endpoint.

## Not yet implemented

A full Docker deployment cannot simply mount the host Docker socket and reuse the operator's systemd credentials. The native deployment is intentionally preserved while the operator service boundary is designed. The optional OpenWebUI confirmation integration is implemented and CI-tested but awaits live verification. Arbitrary sandbox-to-operator artifact downloads, native task-store deletion, browser-based update management and live Windows/macOS target testing remain outstanding. Sandrone is still in development, not a stable v1.0 release.

## Docker-based builds (experimental)

Build a Linux binary in a container without copying any operator configuration or mounting host credentials. From a clean checkout: `docker buildx build -f Dockerfile.build --platform linux/amd64 --output type=local,dest=dist .` (or `linux/arm64`). The export contains the binary, VERSION and SHA256SUMS. The image is a build/export target, not a runnable Sandrone service. Use native installation for deployment. No host Docker socket, NOCA operator home, systemd credential store or target SSH keys are passed into the resulting build environment. The build downloads the pinned upstream noVNC source and Go dependencies and runs Go tests before compiling. Review licensing and redistribution notices before publishing binary packages.

## v0.8 to v0.9 migration candidate

Run `python3 upgrade.py` from a separate checkout of the exact reviewed release commit, as the existing unprivileged Sandrone operator. `--check-only` builds and verifies the current VNC authentication without changing the service. The script detects either existing source path or accepts `--destination`. It recovers the effective running service's deployment values (environment or legacy Go defaults), verifies the primary binding and idle task lists, requires all schedules disabled, preserves the existing Go lock and noVNC bundle, and runs tests offline before asking for the exact target version. A private rollback directory retains the previous binary and full source including its old Git history. It creates a private deployment.env and a systemd user drop-in only if needed; on startup failure it restores the prior source, binary and new configuration files. NOCA, SSH, reverse proxy, authentication data and task state are not replaced. Do not use the independent CLI or submit work during the upgrade. Verify login, live desktop and a manual task after installation.

CI produces a self-contained **unsigned** migration installer artifact, using the exact committed source with `build_release.py`. The GitHub integration cannot create release objects or upload release assets directly. For a signed release, a maintainer must download the candidate, review it, sign it locally with a private Ed25519 key held outside GitHub, and publish the three assets via GitHub Releases. The initial bootstrap may instead use a separately reviewed commit-pinned checkout; it is not a signature-verified release. No private signing key is generated in chat or stored in the repository. The development version remains a prerelease until live testing is complete.

### Proxy-only listener verification

The migration verifies the exact listening address and port belong to the systemd service's main PID using `ss -H -ltnp`, before building and after restarting. It does not attempt a local TCP connection to an HTTP listener that may be restricted to a remote reverse proxy by firewall policy. No firewall rules are changed. This check is not an end-to-end HTTP readiness probe: after migration, verify the existing public HTTPS endpoint from an authorized client. A missing or incorrect service-owned listener still fails the upgrade and triggers rollback.

## Maintenance checkpoint

**v0.9.0-dev.2** is the current development checkpoint; the v0.8.0 baseline remains on `main`.

- Tested application commit: [3845002](https://github.com/n3ptune-cpu/sandrone/commit/3845002273a0f29668ae8c1eedd52702a4ce8ea3).
- [GitHub CI](https://github.com/n3ptune-cpu/sandrone/actions/runs/52387557851) passed, including Go tests, Python tests, syntax checks, Linux amd64/arm64 builds, the Docker build/export job and migration packaging.
- The migration was exercised on an existing Linux installation. Preflight, build and upstream VNC authentication succeeded. The first attempted upgrade rolled back after a direct TCP readiness probe timed out behind a proxy-only firewall. The corrected upgrade verified the service-owned listener and reported successful installation.
- Post-upgrade HTTPS login, interactive desktop/agent operation, binary uploads, live transfers, and OpenWebUI confirmations were not independently verified. These optional integration checks are deferred, not passed.
- No signed release or v1.0 stable release is published. Windows and macOS targets remain experimental. Docker packaging is build-only, not a complete containerized runtime. The updater is CLI-based and requires separately provisioned signing trust.

No further migration is needed for an installation already reporting v0.9.0-dev.2. Retain the private rollback directory. Do not copy deployment configuration or credentials into the repository.

