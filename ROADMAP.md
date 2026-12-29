# Sandrone remediation and expansion roadmap

Status: planning and investigation
Working branch: `work/reliability-vision-windows`
Baseline: v0.9.0-dev.2 (development checkpoint; not a stable release)

This roadmap consolidates the reliability, input, performance, Windows-target and UI work identified during live use. Items remain open until the relevant implementation and acceptance checks have been completed. A successful build or unit test is not evidence of live integration.

## Guardrails

- Preserve the existing Linux operator, primary sandbox/target binding, model routes, history, authentication, VNC configuration and rollback path.
- Keep the existing Qwen4 inference service on the friend's RTX 5060 Ti host. Do not replace the model or move inference as part of this work.
- Keep the Windows VM as a separate NOCA target and sandbox. Do not repurpose the existing Linux target.
- Reach the Windows VM and its controllers over Tailscale only. Do not expose SSH or controller ports to the public internet.
- Keep TLS/controller CA validation, bearer-token authentication, signed controller images/releases and manual approvals enabled.
- Never retry an action with an uncertain outcome until its state has been inspected.
- Do not copy deployment secrets, tokens, private keys, task history or VM data into Git.

## Phase 1 — Reliability and observability

### 1.1 Task lifecycle and recovery
- [ ] Trace how NOCA task states and pending requests are surfaced by Sandrone.
- [ ] Distinguish ordinary browser navigation failures, HTTP errors, controller failures, interrupted calls, clarification requests and genuinely unresolved state-changing actions.
- [ ] Preserve fail-closed behaviour for unknown or state-changing outcomes; do not blanket-disable recovery or approvals.
- [ ] Reconcile task state after an interruption before offering resume/retry.
- [ ] Prevent unnecessary continuation after a verified successful result.
- [ ] Make recovery messages actionable and show what is known, unknown and safe to do next.

Acceptance:
- A read-only browser 404 is reported as a navigation failure, not an ambiguous state-changing action.
- A disconnected browser/controller is distinguishable from a website error.
- An interrupted state-changing action is inspected before any retry.
- A completed task is presented as completed and does not continue making unnecessary tool calls.

### 1.2 Performance diagnostics
- [ ] Record elapsed time for model requests, individual tool calls, browser navigation/observation, recovery, resume and total task execution.
- [ ] Attribute delays to the actual component rather than assuming UI polling is the bottleneck.
- [ ] Review frontend polling and duplicate requests after backend timings are available.
- [ ] Reduce redundant browser navigation, repeated observations and unnecessary model round trips without reducing verification quality.

Acceptance:
- A task report exposes enough timing data to identify its dominant latency source.
- A repeatable browser benchmark can be compared before and after changes.
- Polling remains responsive without overlapping or queuing redundant CLI reads.

## Phase 2 — Real image and file understanding

### 2.1 Multimodal image input
- [ ] Trace the complete path from browser upload through Sandrone, NOCA task input, model adapter and Qwen4 vision endpoint.
- [ ] Confirm the exact supported multimodal request format and whether NOCA v0.0.2 can pass image content or needs a dedicated vision bridge/tool.
- [ ] Deliver image bytes or a supported image reference to the vision-capable Qwen4 endpoint; a filename/path/receipt alone is not image understanding.
- [ ] Preserve the existing text-file attachment workflow.
- [ ] Validate file type, actual content, image dimensions, byte limits and decoding failures.
- [ ] Support multiple images if the runtime interface allows it safely.
- [ ] Return a clear error when an uploaded file is stored but cannot be supplied to vision.

Acceptance:
- A known test image is actually inspected by the model.
- The model can describe visible objects and read legible text.
- A landmark/photo investigation can use image observations as evidence before browser research.
- Unsupported or malformed files fail clearly rather than being silently treated as understood.

### 2.2 Upload and transfer reliability
- [ ] Verify the live reverse-proxy body limit against Sandrone's 8 MiB application limit.
- [ ] Test upload boundaries, empty files, oversized files, interrupted uploads and unsupported media.
- [ ] Verify sandbox upload receipts and task association.
- [ ] Clarify cleanup/retention behaviour for uploaded sandbox inputs.
- [ ] Keep artifact transfer distinct from model vision input and from arbitrary remote filesystem access.

Acceptance:
- Valid files upload reliably up to the documented limit.
- Oversized files receive a clear, consistent rejection at both proxy and application layers.
- A successful upload is not reported as successful vision processing unless the model actually received the image.

## Phase 3 — Windows target over Tailscale

The target is a dedicated Windows VM on the friend's server, separate from the existing Qwen4 inference service and Linux target.

### 3.1 Network and security
- [ ] Install/join Tailscale inside the Windows VM and verify its stable tailnet identity.
- [ ] Verify that the Sandrone/NOCA operator can reach the VM over the tailnet.
- [ ] Verify the actual network path used by the sandbox/controller; do not assume traffic originates from the operator host.
- [ ] Restrict Windows Firewall SSH and controller ports to the required Tailscale/operator/sandbox source addresses.
- [ ] Keep SSH and controller ports off public interfaces.
- [ ] Pin and independently verify the Windows SSH host key.
- [ ] Retain controller HTTPS, registered CA validation and bearer-token authentication.

### 3.2 NOCA registration and workspace
- [ ] Review the existing `register-target.py` flow against the exact Windows VM and current NOCA release.
- [ ] Register the Windows VM as a separate target using the supported signed controller release.
- [ ] Create a separate signed native regular sandbox and link it to the Windows target.
- [ ] Verify the target identity and binding before task execution.
- [ ] Preserve the existing Linux target and its workspace unchanged.

### 3.3 Functional qualification
- [ ] Test terminal commands, PowerShell and filesystem access.
- [ ] Test browser navigation and observations.
- [ ] Test computer/screenshot actions in the intended interactive Windows session.
- [ ] Verify behaviour when the desktop is locked, disconnected or logged out.
- [ ] Test approvals, interrupted tasks, recovery and task completion.
- [ ] Treat the optional live VNC viewer as separate from NOCA computer control; do not weaken a secure VNC configuration just to make the viewer compatible.

Acceptance:
- Windows target health is verified through the actual tailnet path.
- A small terminal task, browser task and harmless GUI task each complete successfully.
- Controller authentication is verified, not inferred from an open TCP port.
- The Windows target remains isolated from public inbound access.

## Phase 4 — UI, diagnostics and release readiness

- [ ] Continue the Fairy-style visual redesign while preserving clear task and approval states.
- [ ] Verify customizable login wallpaper, logo and favicon uploads end to end.
- [ ] Correct version reporting across the UI, API and build metadata.
- [ ] Improve task progress, error details and per-component timing visibility.
- [ ] Verify the UI at desktop and mobile breakpoints.
- [ ] Update README, target onboarding, release notes and CI tests.
- [ ] Run regression tests for the original Linux workspace and the new Windows workspace.

Acceptance:
- No regression to the existing Linux deployment.
- Branding uploads and task-input uploads are independently verified.
- CI passes and deployment checks are recorded accurately.
- v0.9 remains a development candidate until all required live checks pass.

## Source-review findings (not yet live-verified)

- The composer uploads non-text files to the sandbox and receives a path/size/SHA-256 receipt. It then places that metadata in the task query as opaque untrusted data; the uploaded bytes are not part of the task's initial multimodal model message.
- NOCA's `transfer_artifact` is a sandbox↔linked-target file transfer, not an image-to-model interface. Moving an image to a target does not itself make the model see it.
- Sandrone already has a direct, bounded model-router request pattern in `models.go` for model tests: `http://127.0.0.1:8090/v1/chat/completions`. Investigate a dedicated image-analysis request using the existing `noca/general` alias and OpenAI-compatible mixed text/image content. This must be tested against the actual configured route; do not assume the provider accepts images or introduce a second hard-coded model/provider.
- The current frontend calls `refresh()` every 1.5 seconds. While a task is active it refreshes the full task result; each protected CLI read validates the sandbox/target binding first, and these operations share a global execution gate with task actions. The task inventory is refreshed every 10 seconds and activity every 6 seconds. This is a concrete contention candidate, not yet a measured latency diagnosis.
- NOCA v0.0.2 has separate model-compatibility repair and task-recovery paths. Task recovery is used for interrupted or uncertain actions and lost browser sessions; unattended recovery can replan after checking target state. Do not disable it globally. Inspect the task event sequence to determine which path occurred before changing recovery behaviour.

## Findings from the Microsoft headquarters browser task (29 December 2026)

A raw task-state export for task `console-1798544472656-i8umqr` confirms the following. These are observations from one run, not proof of a universal failure mode.

- The browser successfully navigated to Google Maps search for Microsoft Headquarters at One Microsoft Way, Redmond, WA. The subsequent page-content observation contained the Microsoft Headquarters listing and the address `One Microsoft Way, Redmond, WA 98052, United States`.
- After obtaining that result, the agent continued browsing: it returned to Bing and navigated to further Microsoft pages, with the last recorded successful navigation being Microsoft's sales-terms page. The task therefore failed to respect the practical stop condition "open it on Google Maps and leave it there".
- The step contains 29 successful browser observations, 29 tool calls, 30 model requests in usage accounting, 367,307 cumulative input tokens and 2,986 output tokens. This is a substantial cost for a simple lookup and supports adding bounded browsing/search budgets and explicit early-stop conditions after verified success.
- The browser-controller journal identifies the exact failure: `POST /navigation/scroll_to_text` returned HTTP 500 because browser_use raised `BrowserError: Text not found: "98052"`. At that moment the current page was Microsoft's sales-terms URL, whose page content was a 404 page. This is a deterministic failed read-only scroll operation, not evidence that the browser service or Chromium crashed.
- The session was created successfully at 11:41:47 UTC; the browser connected to local CDP and all preceding navigation/content requests shown in the journal returned HTTP 200. After the failed scroll, `/state/get_current_state` returned HTTP 200. Session cleanup succeeded at 11:48:02 UTC and the persistent Chromium process was intentionally left running.
- The journal confirms the exact failed endpoint and error, but does not explain why the planner attempted to find the ZIP code on the sales-terms page. The controller's conversion of an expected `BrowserError` into HTTP 500 caused NOCA to record the generic `service_http_500`/uncertain-call state. Since `scroll_to_text` is read-only and the controller returned a concrete error, this call should be represented as a known failed operation, not an unknown side effect.
- The earlier interpretation that the browser failed approximately 196 ms after execution began was incorrect. The journal shows roughly 2 minutes 27 seconds between session creation and the failing request. Use the journal's UTC timestamps as the authoritative controller timeline for this run.
- The recovery response ("just open it on google maps and leave it there") was consumed and added to requirements, but the subsequent replan ended in `planning_error`. NOCA v0.0.2 deliberately maps unexpected planner exceptions to the generic `planning_error` code; improve safe diagnostics to record exception class, stage, provider/status category and correlation ID without exposing secrets or raw provider payloads.

### Additional remediation items

- [ ] Define explicit task stop conditions: once the requested destination is verified and the user asks to leave it open, stop browsing and preserve that browser session.
- [ ] Add a bounded tool-call/model-request/search budget with clear progress and stop/ask behaviour before unbounded exploration.
- [ ] Preserve successful observations and allow a safe "finish here / leave current page open" recovery path that does not launch a new research plan.
- [ ] Add a browser-service HTTP 500 diagnostic trail with endpoint class, request correlation ID, mutating/read-only classification and safe side-effect reconciliation. Do not retry uncertain actions blindly.
- [ ] Make Activity event timestamps and raw observation sequence consistent; expose per-call timing and correlation IDs.
- [ ] Improve planner failure diagnostics while retaining secret/provider-message redaction.
- [ ] Add regression tests for early stopping after a verified result, browser HTTP 500 during a potentially mutating call, and recovery instructions that request no further research.

### Controller-log findings (29 December 2026, UTC)

- `noca-browser.service` was active and listening on port 8001. The session initialized successfully, connected to the local Chromium CDP endpoint, and reported "Browser session started successfully".
- The failing request was `POST /navigation/scroll_to_text` with text `98052`; browser_use raised `BrowserError: Text not found: "98052"`, which the controller returned as HTTP 500.
- The error occurred while the current page was Microsoft's sales-terms URL and its extracted page content said the requested page could not be found. A subsequent current-state request succeeded.
- Session cleanup also succeeded; Linux shared-CDP mode deliberately kept the persistent Chromium process running. The empty `noca-chromium.service` journal therefore does not indicate a Chromium crash.
- The sandbox clock was synchronized and set to UTC, matching the journal's `+00:00` timestamps.

### Operator-side log investigation (29 December 2026)

- The actual Sandrone backend is the systemd user unit `nsx-agent-console.service` under `noca-operator`, not a PM2 process or system-wide service.
- Its stdout/stderr are attached to a journald stream socket. The only retained entry found for PID 1129431 is the startup line ("Sandrone listening on 172.16.0.4:17890"); no task-time request or planner exception entries were present in the queried window.
- The NOCA router process (PID 18362) writes stdout/stderr to `~/.noca/router.log`; that file was only 70 bytes and last modified on 28 December 2026 at 16:37 UTC, so it contains no useful evidence for the 29 December task.
- This is an observability gap, not evidence that the router or console failed. Do not attribute the `planning_error` to the model endpoint without further evidence.
- In NOCA v0.0.2, `planner.py` catches otherwise-unclassified exceptions and returns the generic `planning_error`. `audit.py` can emit a model error class for provider-request failures, but the planner's final catch-all does not preserve the unexpected exception class or failing stage. Add safe diagnostic metadata (exception class, stage, request/correlation ID, and provider status category) while redacting raw prompts, credentials, headers and provider response bodies.

### Updated remediation items

- [ ] Convert expected browser-use errors such as "text not found", stale element and unsupported action into structured, non-500 tool failures with clear retry guidance.
- [ ] Ensure NOCA distinguishes a deterministic failed read-only call from a genuinely uncertain state-changing call; do not request recovery approval for a known failed scroll.
- [ ] Preserve the current browser state and successful observations after a failed read-only action, so the agent can return to the last verified result without restarting research.
- [ ] Add regression coverage for `scroll_to_text` on a page that does not contain the requested text, including a 404 page.
- [ ] Investigate why the planner continued from the verified Google Maps result to Bing and then the Microsoft sales-terms page, and why it searched for `98052` there.
- [ ] Retrieve Sandrone/NOCA operator logs from NSX-NICOLE for the subsequent `planning_error`; browser-controller logs alone do not expose the planner exception.

## Current known gaps

- The v0.9 upload path stores non-text files in the sandbox and records a path/receipt. That alone does not deliver image pixels to the model's vision input.
- The example NGINX configuration documents an 8 MiB request limit; the live reverse-proxy configuration still needs verification.
- Windows onboarding and registration tooling exist, but the target has not yet been live-qualified.
- Tailscale-only Windows reachability and the real controller/sandbox source path still need to be verified.
- Browser recovery and observed task latency require runtime evidence before selecting code-level changes.

## Execution order

1. Establish a reproducible baseline and inspect current runtime/NOCA capabilities.
2. Fix task lifecycle and add timing diagnostics.
3. Implement and verify the image-to-vision path and upload handling.
4. Qualify the Windows target over Tailscale.
5. Finish UI polish, documentation and regression/release checks.

Do not mark an item complete based solely on a source-code change, a successful compilation or a TCP health check.
