# Linux CLI for background Roblox accounts

## Objective and first milestone

From SSH, an operator can start two accounts in the same target experience on one Linux machine, close the SSH connection, check which accounts are still in-game, interact with one account, and stop it without disturbing the other. Each account runs the full player on its own off-screen display. A temporary interactive view is acceptable for initial sign-in, MFA, and troubleshooting. Normal operation should require only the CLI.

Use **one persistent account profile per container** as the first design to evaluate. Sober runs the Android client on Linux and explicitly declines multi-instance support. Containers can separate application data, display sockets, and session services, but whether two containerized clients can authenticate, render on a shared GPU, and join concurrently is an open engineering question. Keep a single-client baseline to distinguish container failures from host or experience compatibility issues. [Sober FAQ](https://vinegarhq.org/Sober/FAQ/index.html) · [Sober installation requirements](https://vinegarhq.org/Sober/Installation.html)

## Proposed boundaries

| Component | Responsibility |
| --- | --- |
| Go CLI | Validate account aliases, place IDs, and profile names. Submit operations over a local Unix socket. Support human-readable and JSON output. |
| Host supervisor | Run under systemd independently of SSH. Reconcile desired state, schedule launches, enforce host budgets, and record outcomes in SQLite. |
| Podman worker | Start a container with a dedicated profile volume, private display, session bus, and runtime directory. Include the compositor, portal services needed for launch, client, and session observer in its accounting boundary. |
| Session observer | Timestamp evidence of process health, game join, disconnect, and last confirmed game activity. Expose the source and age of evidence. |
| Interaction driver | Deliver a small set of named game actions to a specific worker through its private compositor. Release held inputs on timeout, cancellation, and shutdown. |

Keep an immutable runtime image separate from the writable profile and disposable session files. Give each profile one writer. Protect persistent login data with host-user-only permissions. Use client-managed interactive login and keep passwords, cookies, launch tickets, screenshots, and raw join URLs out of routine logs. Use local sockets for both administration and temporary display access. Record the tested kernel, GPU driver, compositor, Flatpak runtime, Sober build, and client version with each benchmark.

## Stage 1 — Prove same-host isolation

1. Inventory the target Linux host. Check CPU features, GPU render node and driver, RAM, free disk, cgroup v2 controllers, rootless Podman, Flatpak, and user-service persistence after logout. Run Sober directly under a normal graphical session and join the target place. Capture the renderer, join time, and player identity.
2. Bring up one rootless container with its own home volume, runtime directory, D-Bus session, and headless Wayland compositor. Pass through the required GPU device and verify the renderer **inside the client environment**. Test Flatpak sandbox startup, permissions, and the URI portal under this configuration. Record the exact working image and launch invocation. Sober documents a dependency on OpenURI for Roblox links. [Sober troubleshooting](https://vinegarhq.org/Sober/Troubleshooting.html)
3. Sign in through a temporary local view, close it, launch the place from SSH, and confirm membership from a second player's roster or an owned test server. Disconnect SSH, reconnect, and repeat after a container restart. Confirm that the same account remains signed in.
4. Start a second container with distinct volumes, sockets, and account credentials. Join both to the same server where possible. Verify both user IDs independently. Send input to A, stop A, and restart A while watching B. Inspect effective cgroups and GPU use to catch helpers escaping the container budget.
5. Save a two-account result with symptoms and relevant redacted logs for each failure. If nested sandboxing or graphics blocks the container route, test one account per lightweight VM with a working virtual or passed-through GPU and repeat the same checks. If only separate hosts pass, deliver a one-worker-per-host backend and label single-host density unresolved.

**Exit test:** Both distinct accounts join concurrently with the monitor disconnected, retain the correct profiles after restart, survive SSH logout, and can be controlled independently. A live container PID alone cannot pass this test.

## Stage 2 — Build the operator workflow

Implement these commands against the verified worker backend. These are proposed interfaces.

```sh
rbxctl doctor
rbxctl account add alice
rbxctl login alice
rbxctl start alice --place 12345 --profile baseline
rbxctl status --json
rbxctl logs alice --since 10m
rbxctl action alice jump
rbxctl stop alice
```

Store account alias, expected Roblox user ID, volume reference, desired state, place ID, resource profile, and current operation ID. Separate process state from game state in status. For example, a running worker can have game state joining, in-game, disconnected, or unknown. Show the last observation and its timestamp. On worker recreation assign a fresh generation identifier so a delayed event from an old worker cannot mark its replacement healthy.

Serialize mutations per account. Repeating a start with the same parameters should return the existing operation. Conflicting start parameters should produce an explicit conflict. Commit a stop request before cancelling joins, actions, or retries. On supervisor restart, discover labelled containers, reconcile against SQLite, and report unrecognized workers for inspection. On partial startup failure, clean up only the disposable resources owned by that operation.

**Exit test:** Exercise duplicate starts, simultaneous start/stop, a failed join, an expired login, and a supervisor crash during launch. Verify at most one worker writes each profile and a stopped account stays stopped after reconciliation.

## Stage 3 — Observe game presence and recover

Use an owned test place for ground truth. Log server join/leave events with user ID, server job ID, and timestamp. For external experiences, evaluate client-visible join and disconnect cues against a manual roster observation. Version any parser or UI detector with the runtime. Expire stale evidence and show unknown when membership cannot be established. Track process uptime, confirmed session duration, and reconnect count separately.

Classify failures as client exit, display failure, network loss, observed idle disconnect, login required, or unknown. Retry transient failures with capped exponential backoff, jitter, and a host-wide launch limit. Pause on authentication prompts or repeated failures. Preserve the reason for the preceding session ending, including when a rejoin succeeds.

**Exit test:** Kill a worker, interrupt networking, invalidate a test login, leave one client idle, and restart the supervisor. Confirm each case produces an accurate status or unknown, a bounded recovery decision, and an auditable event sequence.

## Stage 4 — Limit resources and establish capacity

1. Benchmark one account through cold launch, login, join, settled gameplay, and an input action in the target experience. Sample cgroup CPU usage and throttling, memory current/peak and OOM events, host memory pressure, GPU utilization and VRAM where available, and p95 join and action latency. Capture host idle usage and repeat runs under the same place and client version.
2. Add baseline and density profiles. Tune one variable at a time: off-screen output size, supported graphics-quality or frame-rate settings, CPU weight under contention, CPU quota if needed, and memory limits. Apply memory pressure control before a hard maximum and reserve burst capacity for joining. Confirm limits cover the client and its helpers. GPU accounting and control are driver-specific; treat measured GPU saturation as a host admission constraint. [systemd resource controls](https://www.freedesktop.org/software/systemd/man/latest/systemd.resource-control.html)
3. Stagger cold starts. Increase concurrency one account at a time through the first failing level. At each level run the same join/action workload, record p95 latency and session losses, then repeat with one extra cold launch during steady state. Compare shared-GPU use with the single-client baseline and flag software rendering.
4. Set a per-host admission limit from the highest **repeatedly passing** level, with explicit headroom for the OS and recovery. Queue excess accounts and show the limiting resource. If a profile causes throttling, OOM kills, or missed actions, revert it and lower admission before retrying.

**Proposed acceptance targets:** At the advertised capacity, complete a two-hour soak with zero OOM kills and zero unexplained disconnects, p95 join time below twice the single-account baseline, and p95 acknowledgement of the chosen test action under two seconds. Use the validated interaction from Stage 5 for the long soak. Publish measured hardware, experience, settings, and maximum passing concurrency alongside the result.

## Stage 5 — Interact with the game and verify idle behavior

Roblox documents automatic disconnection after at least 20 minutes of inactivity. Its client-side Idled event reports idle time and stops firing when activity resumes. Whether an action delivered through an off-screen compositor registers as activity in a particular live client needs an end-to-end test. [Roblox Player.Idled](https://create.roblox.com/docs/reference/engine/classes/Player#Idled)

1. Implement a manual action first. In a test place with a clear landing area, deliver a bounded jump press/release to one account's game surface. Confirm the character jumps through an independent observation, then repeat with two accounts and verify only the intended character moves. Refuse delivery when focus belongs to login, chat, a menu, or an unknown surface.
2. Add an opt-in per-account activity schedule with a named action, interval, and place ID. Start with one jump every ten minutes as a test hypothesis. Arm only after a confirmed join to the configured place. Pause on stale presence, focus loss, teleport, or disconnect. Cancel pending inputs on stop and avoid replaying overdue actions after suspension.
3. In an owned test place, record idle notifications, observed jumps, and server membership. Run two accounts side by side for 60 minutes, one scheduled and one idle. Swap their roles on a second run. Record whether the idle control disconnects, whether activity resets the idle signal, and whether the active account stays in the same server continuously. Disable automatic rejoin for this experiment.
4. Repeat at the proposed density limit and in the intended experience where observations are available. If input is delivered but the client still times out, report the result and keep recovery as a separate capability. If the control also stays connected, repeat before attributing the outcome to the schedule.

**Exit test:** The control exhibits the expected idle behavior, the scheduled account remains continuously joined across multiple idle windows in both role assignments, and the second account receives no stray input. Report support per tested runtime, experience, and action.

## Stage 6 — Package and operate

Ship the CLI and supervisor, versioned worker image recipe, systemd unit, example configuration, and a short runbook for provisioning, login renewal, resource profiles, and recovery. Test installation on a clean host. Keep runtime upgrades reversible where client compatibility permits. Validate a new image with one test account before moving other accounts. Back up supervisor metadata separately from sensitive profiles and exercise restoration with a stopped test account.

**Release check:** From a fresh install, enroll two accounts, start them from SSH, close the operator connection, observe membership and scheduled actions through the soak, stop one account, and reboot the host. Verify desired-state recovery, isolation, measured resource limits, and the reason for every session end. Publish outstanding limitations about hardware, third-party experience visibility, or client updates with the tested configuration.
