# Sandrone target onboarding (NOCA v0.0.2)

Sandrone is a Linux operator application. NOCA's controllers support Windows amd64, Linux amd64/arm64 (X11), and macOS arm64 (Aqua). A signed controller release exists for Windows: [v0.0.2 release](https://github.com/NVIDIA/NOCA/releases/tag/v0.0.2). See [official target registration](https://github.com/NVIDIA/NOCA/blob/v0.0.2/hosted_docs/docs/docs/vm-byovm.mdx) and [platform requirements](https://github.com/NVIDIA/NOCA/blob/v0.0.2/hosted_docs/docs/quickstart/requirements.mdx).

## Windows (recommended separate VM)

1. Prepare a dedicated Windows x64 VM on a restricted network, with an interactive user account that has the permissions NOCA needs for controller installation. Avoid personal files, production credentials, and existing production hosts. Use a standard user for routine agent operation where supported. Take a VM snapshot before installing the controllers.
2. From an administrator console, install OpenSSH Server if absent. Ensure its firewall rule is restricted to the actual authorized operator IP before allowing inbound SSH. Keep password authentication restricted to that isolated management path; NOCA's unattended registration expects an SSH password. Windows SSH service configuration varies between installations. Do not expose it to the internet. A logged-in, unlocked interactive desktop is required separately; SSH and Windows Session 0 are not interactive desktop sessions.
3. Obtain the raw public SSH host key from the Windows console (e.g. `C:\ProgramData\ssh\ssh_host_ed25519_key.pub`, if that key exists), verify the fingerprint locally and transfer the **public** key to the NOCA operator. Never transfer the private host key.
4. Restrict controller ports TCP 8000, 8001 and 8002 to the authorized operator/sandbox path. Determine the real source addresses in your deployment before changing firewall rules; do not assume all traffic originates at the operator IP. NOCA uses HTTPS with a registered controller CA and bearer token; leave these enabled. Windows provisioning installs controllers through SSH and uses an interactive scheduled task. It may download its own Chromium x64 copy if no compatible browser is configured.
5. Finish or stop all active tasks. As the NOCA operator, stop Sandrone to prevent new tasks/schedules and run the guided registration utility:

   ```bash
   systemctl --user stop nsx-agent-console.service
   python3 register-target.py
   systemctl --user start nsx-agent-console.service
   ```

   The tool checks the registered target inventory, uses a manually verified SSH public key, pins the controller release, obtains the password through `getpass` and passes it only on stdin. The CLI installs upstream controllers and stores credentials with its configured protected backend. It does not automatically retry a failed or uncertain registration. It does not create a Windows VM, open firewall rules, enable SSH, or grant administrator permissions. If a target is partly installed, inspect it and the NOCA registry before retrying.
6. In Sandrone, open Desktops, refresh and check health. These checks are bounded TCP probes, not proof of TLS authentication or an interactive desktop. Verify the registration and target identity. In Sandboxes, create a new signed native regular sandbox, link it to this target and run separate small tests for terminal (`whoami`, hostname, PowerShell), browser (example.com), and computer (screenshot and harmless GUI interaction). Keep ordinary approvals enabled initially. Never repeat an unresolved action before inspecting its effects.
7. Optional live viewer: NOCA BYOVM provisioning does not supply a VNC server. Install a supported Windows VNC server configured to serve the same interactive desktop, use the strongest security it supports, and restrict it to a private/loopback listener. Sandrone's current viewer supports RFB 3.8 classic VNC authentication over an already protected SSH tunnel. Do not downgrade an existing secure VNC installation merely for compatibility; the NOCA computer controller can still operate without Sandrone's viewer. Configure a restricted persistent tunnel on the operator (local loopback 15942–15999) and add the mapping through Desktops. RDP is not a VNC transport and is not embedded by Sandrone. RDP disconnect/locking can interrupt desktop automation; test with the VM console.

## Linux

The existing manually configured Linux target continues to work unchanged. The pinned NOCA v0.0.2 docs explicitly say managed Linux-operator-to-Linux-target provisioning is restricted with the protected VM store. A generic Sandrone button that requests root access would not solve this. Use signed standalone controllers, TLS, a protected bearer token, a dedicated interactive X11 account, and a tested registration process for that platform. Do not grant the Sandrone operator root/sudo to circumvent the restriction. Linux Wayland capture is not supported by this NOCA visual backend.

## macOS

NOCA publishes a macOS arm64 controller package. Remote Login, an unlocked Aqua desktop, and Screen Recording and Accessibility permissions for the actual controller binary are required. No live macOS integration testing has been done. Sandrone has no automated macOS setup wizard in this release.

## Health versus readiness

A healthy TCP connection is not enough: a browser controller can still be active while Chromium is gone, and a desktop controller can be active while the session is locked. The Sandrone diagnostics page does not probe arbitrary hosts, does not transmit controller tokens, and does not restart remote services. Use actual small tasks and the target console to qualify each layer. Linux operators can run `noca vm services status <registered-target>` for upstream managed installations; standalone controller deployments may instead need platform-local service checks.
