# Release engineering

The repository is intended to contain source only, not operator secrets, NOCA runtime data, credentials, backups or task history. A source archive from this project contains the Sandrone application code, not a fully provisioned NOCA/OpenShell operator.

## v0.9.0-dev.7 candidate from v0.9.0-dev.6

- In Agent workspace, enable **Desktop guidance** once per browser and workspace for new graphical tasks. This adds visible, reviewable workflow advice to the raw task query. Leave it off for other workloads. Files, live guidance, scheduled jobs and external clients retain their original paths.
- The activity feed shows validation failures, rejected targets, expired observations and planner corrections. Request and tool timings use matching event IDs within the current activity window. Step token counts include cached input and exclude separate planning calls.
- Retry exhaustion and failed replanning now appear together when both are reported. Check the desktop for partial changes before retrying.
- Guidance cannot enforce model responses, extend observation lifetimes, or modify NVIDIA's retry budget. No model routes, privileges or approval settings change.

Before release, run the Go and browser suites with dependencies installed, plus `node test_desktop_guidance.cjs`. Verify ordinary Notepad typing, selection and multiline input in a disposable document with guidance enabled. Compare with guidance off. Check for duplicate text and use the persisted task events to verify action arguments.

## v0.9.0-dev.6 candidate from v0.9.0-dev.5

The footer and Settings now use the embedded VERSION. Manual tasks poll sooner while running. The workspace defers routine history and activity reads during pending decisions. The response timer covers recording and resuming together. Image analysis requests a concise answer in one step. The Windows readiness script adds architecture, address and public host key checks without changing the target.

Verify a manual approval and a fresh image after upgrading. Windows controller setup remains separate and experimental.

## v0.9.0-dev.5 candidate from v0.9.0-dev.4

Image tasks request the Sandrone MCP reader by default. No desktop transfer or separate vision endpoint is needed. Fresh installs offer registration. Upgrades preserve the operator registry and require a configured reader for image tasks. See README.md for setup and removal.

Check discovery with `noca mcp check sandrone --sandbox <sandbox-id>`. Submit a fresh JPEG or PNG with a unique detail and confirm one reader invocation, accurate output and task completion. Check that the task made no desktop transfer. Test Pocket ID, live desktop and a text task before resuming schedules.

## v0.9.0-dev.4 candidate from v0.9.0-dev.3

The composer previews images locally and passes sandbox file references to the agent. For visual questions the agent is asked to use native transfer and desktop screenshot tools. No independent inference request is made by the uploader. The desktop may retain a file copy. Review access before submitting sensitive images. The old vision environment is unused but preserved for rollback.

Verify on a test image with a unique, visible detail. Confirm transfer, viewer, native screenshot, inspection and final answer in the same run. Check authentication, VNC and manual approvals before re-enabling schedules. Test one-time browser pause limits using a noncritical task. Run test_monitor_browser.py with Playwright and Chromium for the isolated UI checks.

## Previous candidate — v0.9.0-dev.3

This candidate upgrades the previously deployed v0.9.0-dev.2 checkpoint. It adds configurable image inspection through an OpenAI-compatible vision endpoint, while keeping the local NOCA `noca/general` route as the default. JPEG, PNG and GIF images are sent as actual pixels; WebP and other formats are rejected. A valid vision completion is required before an image upload is accepted.

The candidate's local verification includes Go tests, Go vet, JavaScript syntax validation and Python upgrade/release tests. Live inference against CYRENE or another separately configured endpoint, post-upgrade HTTPS login, interactive desktop/agent operation and a live image-upload task have not yet been verified. This is a development candidate, not a signed GitHub release or v1.0 stable release.

The vision endpoint can be configured through a dedicated systemd user drop-in and private environment file. Do not put endpoint credentials in the repository or the managed `deployment.env`. A separately configured endpoint receives image pixels directly and is outside NOCA's multimodal input guardrails; use only an access-controlled endpoint trusted by the operator.


## Build and installation

Use the pinned NOCA v0.0.2 source checkout and the compatible Go toolchain; the fresh installation wizard (`install.sh`) copies the upstream noVNC bundle and checksum material, resolves Go dependencies with the public checksum database, runs tests and builds. Existing NSX deployments use the version-specific upgrade installer. The upgrade refuses unexpected source modifications and active tasks, retains the existing noVNC directory, checks that the release's required dependency versions are compatible with the installation, then builds using the installation's exact existing go.mod and go.sum (including its NOCA-provided golang.org/x/net version). It runs tests before replacement and preserves the previous source and binary for rollback. Stop Sandrone before manual configuration maintenance. Review the current installation paths in the README.

## GitHub

The included `.github/workflows/ci.yml` defines Linux amd64/arm64 builds, tests using actual Go dependencies, and downloadable binary artifacts with checksums. The v0.9.0-dev.2 checkpoint passed GitHub CI ([run 52387557851](https://github.com/n3ptune-cpu/sandrone/actions/runs/52387557851)); v0.9.0-dev.3 has not yet run through GitHub CI. CI does not publish releases or modify remote hosts automatically.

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

## v0.9 development upgrade

Run `python3 upgrade.py` from a separate checkout of the exact reviewed release commit, as the existing unprivileged Sandrone operator. `--check-only` builds and verifies the current VNC authentication without changing the service. The script detects either existing source path or accepts `--destination`. It recovers the effective running service's deployment values (environment or legacy Go defaults), verifies the primary binding and idle task lists, requires all schedules disabled, preserves existing Go dependency versions and checksums and the noVNC bundle, and runs tests offline before asking for the exact target version. Image header validation uses Go's standard library. The release manifest retains the existing indirect `golang.org/x/net v0.64.0` requirement used by the Gorilla WebSocket dependency and matching the current NSX-NICOLE installation. The upgrade checks that every dependency required by the release is present at the same version in the installed source, then copies the installed `go.mod` and `go.sum` into its staging directory and builds against that exact lock. This preserves the NOCA-provided `golang.org/x/net` version without a downgrade or dependency replacement. A private rollback directory retains the previous binary and full source including its old Git history. It creates a private deployment.env and a systemd user drop-in only if needed; on startup failure it restores the prior source, binary and new configuration files. NOCA, SSH, reverse proxy, authentication data and task state are not replaced. Do not use the independent CLI or submit work during the upgrade. Verify login, live desktop and a manual task after installation.

CI produces a self-contained **unsigned** migration installer artifact, using the exact committed source with `build_release.py`. The GitHub integration cannot create release objects or upload release assets directly. For a signed release, a maintainer must download the candidate, review it, sign it locally with a private Ed25519 key held outside GitHub, and publish the three assets via GitHub Releases. The initial bootstrap may instead use a separately reviewed commit-pinned checkout; it is not a signature-verified release. No private signing key is generated in chat or stored in the repository. The development version remains a prerelease until live testing is complete.

### Proxy-only listener verification

The migration verifies the exact listening address and port belong to the systemd service's main PID using `ss -H -ltnp`, before building and after restarting. It does not attempt a local TCP connection to an HTTP listener that may be restricted to a remote reverse proxy by firewall policy. No firewall rules are changed. This check is not an end-to-end HTTP readiness probe: after migration, verify the existing public HTTPS endpoint from an authorized client. A missing or incorrect service-owned listener still fails the upgrade and triggers rollback.
