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

## Not yet implemented

A full Docker deployment cannot simply mount the host Docker socket and reuse the operator's systemd credentials. The current native deployment is intentionally preserved. A future container architecture needs a defined operator service boundary and separate credential handling. The package does not install a self-updater that downloads and runs arbitrary releases; release authenticity and rollback design are required first. Native Windows/Linux/macOS target testing is separate from application CI. Full multi-user task execution with per-user approvals, remote arbitrary binary artifact transfer, image attachments, continuous target readiness monitoring, native task-store deletion and direct in-chat OpenWebUI approvals remain outstanding. Sandrone v0.8.0 is a development milestone, not a stable v1.0 release.
