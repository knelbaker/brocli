# Linux CLI for background Roblox accounts

## Objective and first milestone

From SSH, an operator can start two accounts in the same target experience on one Linux machine, close the SSH connection, check which accounts are still in-game, interact with one account, and stop it without disturbing the other. Each account runs the full player on its own off-screen display. A temporary interactive view is acceptable for initial sign-in, MFA, and troubleshooting. Normal operation should require only the CLI.

Use **Mocktail with one persistent account profile per container** as the first design to evaluate. Mocktail runs the Android Roblox client through SDL3 and Vulkan or OpenGL. Its maintainers explicitly decline multi-instance launching. Their FAQ supplies no two-container test result. Treat concurrent joins as a feasibility experiment. Establish a single-client baseline first and record any restriction the stock runtime reports as a compatibility finding. [Mocktail README](https://github.com/komaruworld/mocktail#readme) · [Multi-instance FAQ](https://github.com/komaruworld/mocktail/blob/main/FAQ.md#can-i-run-multiple-roblox-instances)

## How to pick up this plan

The repository starts with this plan and an empty README. All file names and commands below describe work to implement. Use the numbered work items as units of work. Finish each by recording the exact check you ran, its result, and the next outstanding item in your handoff. For a hardware check, include the runtime versions and the observation that established success. If a GPU host, account owner, or test place is unavailable, identify the missing prerequisite and continue with the items marked local.

| Order | Work items | Where to run | What unlocks the next step |
| --- | --- | --- | --- |
| 1 | 1a–1c | Linux GPU host, two distinct test accounts, operator for first login | Reproducible two-account evidence, or a documented fallback result |
| 2 | 2a–2c | Local with a fake worker, then GPU host with real worker | CLI lifecycle and crash recovery pass against both |
| 3 | 3a–3b | Local event fixtures, then live test place | Reliable membership signal or explicit unknown state |
| 4 | 4a | GPU host | Resource sampler and single-account baseline |
| 5 | 5a–5b | Local scheduler tests, then two accounts in test place | Verified action routing and controlled idle experiment |
| 6 | 4b, then 6a–6b | GPU host, then a fresh installation | Measured capacity, reproducible installation and recovery |

The local parts of 2a, 2b, and 3a can proceed while hardware testing is pending. Keep experimental launch arguments in the Stage 1 scripts until they work on the target host. Use the validated script as the reference for the production worker adapter.

## Proposed boundaries

| Component | Responsibility |
| --- | --- |
| Go CLI | Validate account aliases, place IDs, and profile names. Submit operations over a local Unix socket. Support human-readable and JSON output. |
| Host supervisor | Run under systemd independently of SSH. Reconcile desired state, schedule launches, enforce host budgets, and record outcomes in SQLite. |
| Podman worker | Start a container with a dedicated profile volume, private display, session bus, and runtime directory. Include the compositor, client, session observer, and any launch helpers used by the verified configuration in its accounting boundary. |
| Session observer | Timestamp evidence of process health, game join, disconnect, and last confirmed game activity. Expose the source and age of evidence. |
| Interaction driver | Deliver a small set of named game actions to a specific worker through its private compositor. Release held inputs on timeout, cancellation, and shutdown. |

Keep an immutable runtime image separate from the writable profile and disposable session files. Give each profile one writer. Protect persistent login data with host-user-only permissions. Use client-managed interactive login and keep passwords, cookies, launch tickets, screenshots, and raw join URLs out of routine logs. Use local sockets for both administration and temporary display access. Record the tested kernel, GPU driver, compositor, Flatpak runtime, Mocktail version and commit reported by Flatpak, and Roblox client version with each benchmark.

## Stage 1 — Prove same-host isolation

1. Inventory the target Linux host. Check CPU features, GPU render node and driver, RAM, free disk, cgroup v2 controllers, rootless Podman, Flatpak, and user-service persistence after logout. Run the stable Mocktail Flatpak in a normal host graphical session and join the target place. Capture the renderer, join time, and player identity.
2. Bring up one rootless container with its own home volume, runtime directory, D-Bus session, and headless Wayland compositor. Pass through the required GPU device and verify the renderer **inside the client environment**. Use the same Flatpak build as the host baseline. Test sandbox startup and first-run APK download, then verify interactive sign-in and a manual join. Separately test how to open the target place from SSH and record the exact working invocation. If only the manual join succeeds, leave CLI place launch pending.
3. Sign in through a temporary local view, close it, launch the place from SSH, and confirm membership from a second player's roster or an owned test server. Disconnect SSH, reconnect, and repeat after a container restart. Confirm that the same account remains signed in.
4. Start a second container with distinct volumes, sockets, and account credentials. Join both to the same server where possible. Verify both user IDs independently. Send input to A, stop A, and restart A while watching B. Inspect effective cgroups and GPU use to catch helpers escaping the container budget.
5. Save a two-account result with symptoms and relevant redacted logs for each failure. If nested sandboxing or graphics blocks the container route, test one account per lightweight VM with a working virtual or passed-through GPU and repeat the same checks. If only separate hosts pass, deliver a one-worker-per-host backend and label single-host density unresolved.

**Exit test:** Both distinct accounts join concurrently with the monitor disconnected, retain the correct profiles after restart, survive SSH logout, and can be controlled independently. A live container PID alone cannot pass this test.

### Work items and evidence

**1a. Establish the reference run.** Start with a Linux operator shell. Capture the outputs below in a local run directory. For a missing command, record the missing dependency. For missing render devices, inspect the host GPU setup before changing the worker image.

```sh
uname -r
lscpu
ls -l /dev/dri
cat /sys/fs/cgroup/cgroup.controllers
podman info
flatpak info space.bigrat.mocktail
loginctl show-user "$USER" -p Linger
```

If the stable package is missing, install it with `flatpak install flathub space.bigrat.mocktail`. Launch it with `flatpak run space.bigrat.mocktail` and let the first-run client download finish. For startup failures inspect `~/.var/app/space.bigrat.mocktail/.local/state/mocktail/logs/latest.log` under the relevant worker's home. Record the failing step and a redacted diagnostic. [Installation](https://github.com/komaruworld/mocktail#install-with-flatpak) · [Log locations](https://github.com/komaruworld/mocktail/blob/main/FAQ.md#where-can-i-find-logs-for-a-bug-report)

Have the operator sign in to the normal client. Record the place ID, time from launch request to observed join, and which account appeared in the roster. Keep this run as the comparison when diagnosing a failed container launch.

**1b. Build the smallest working image.** Put the image recipe in `worker/Containerfile`, session startup in `worker/entrypoint.sh`, and the reproducible host invocation in `scripts/probe-worker.sh`. Give the probe an account alias and place ID. Start the private runtime directory and D-Bus session first, then the compositor and Mocktail. At each step probe the resulting socket or service and impose a startup deadline. Print the failing component on timeout. Verify GPU rendering, launch-link delivery, and interactive login separately. For example, a player that opens its home screen but never joins calls for checking whether the launch request reached the client and whether it identified the correct place before changing graphics settings.

**1c. Repeat with two profiles.** Label the workers A and B. Record each alias, expected user ID, container ID, volume name, display socket, and observed user ID. Verify A then B, stop A, verify B in the roster again, then recreate A from its own volume. Keep a redacted results table with one row per step in `docs/compatibility.md`. Mark an unrun case as pending. If both clients return the same user ID, compare profile mount sources and login sessions before running isolation tests again.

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

### Implementation order

**2a. Define the CLI and local API.** Put argument parsing in `cmd/rbxctl`, daemon startup in `cmd/rbxctld`, and shared request/response types in `internal/api`. Use JSON over HTTP on an owner-only Unix socket under the user's runtime directory. Start with account creation and status before adding lifecycle commands. Have `account add` accept an expected numeric user ID by flag or interactive prompt. Store place and user IDs as decimal strings at the API boundary. Reject aliases containing path separators and unknown profile names before creating any resource. Return an operation ID when a start is accepted. Scripts can poll status for the eventual join outcome.

**2b. Persist intent and test races locally.** Use `internal/store` for SQLite migrations and `internal/supervisor` for state transitions. Start with an accounts table keyed by alias, a unique profile volume, desired state, requested settings, operation ID, and worker generation. Keep timestamped events in a separate table keyed by account and generation. Implement a fake worker with controllable start, stop, discovery, and failure results. Test these specific sequences against a temporary database:

| Stimulus | Expected outcome |
| --- | --- |
| Two identical starts arrive together | Both callers receive the same operation ID and the fake records one launch |
| Stop arrives while launch is waiting | Stop intent persists, the late launch is cleaned up, and no retry is queued |
| Daemon exits after worker creation but before recording its ID | Restart discovers the worker by account and generation labels and adopts it once |
| An old worker emits a delayed joined event | Its event cannot change the replacement worker's status |

**2c. Connect the real backend.** Implement the proven probe sequence in `internal/worker`. Pass arguments individually to Podman, label every owned container, and distinguish disposable runtime storage from the persistent profile. Implement `login` as exclusive access to that profile and instruct the operator how to open and close its temporary view. Implement `doctor` from the Stage 1 checks. Run `go test ./...` locally, then repeat start, status, stop, and daemon restart with the real worker. Wire the action command to the live driver in 5a. Until then return a clear unsupported result.

## Stage 3 — Observe game presence and recover

Use an owned test place for ground truth. Log server join/leave events with user ID, server job ID, and timestamp. For external experiences, evaluate client-visible join and disconnect cues against a manual roster observation. Version any parser or UI detector with the runtime. Expire stale evidence and show unknown when membership cannot be established. Track process uptime, confirmed session duration, and reconnect count separately.

Classify failures as client exit, display failure, network loss, observed idle disconnect, login required, or unknown. Retry transient failures with capped exponential backoff, jitter, and a host-wide launch limit. Pause on authentication prompts or repeated failures. Preserve the reason for the preceding session ending, including when a rejoin succeeds.

**Exit test:** Kill a worker, interrupt networking, invalidate a test login, leave one client idle, and restart the supervisor. Confirm each case produces an accurate status or unknown, a bounded recovery decision, and an auditable event sequence.

### Observation and recovery tasks

**3a. Define evidence before writing a detector.** In `internal/observer`, define an observation with account, generation, timestamp, source, event kind, and optional place and server IDs. Have an owned test place periodically report its current roster in addition to logging joins and leaves. For external experiences, collect short redacted examples of the cues actually visible on the tested client. Turn those into fixtures for joined, disconnected, login screen, and unrecognized screen. A join must match the expected account and target whenever that evidence is available. Expose evidence limitations in status. Define expiry relative to the sampling period, initially three missed samples. Test expiry with a fake clock.

**3b. Bind retries to current intent.** Give each account one pending retry timer. As an initial policy, retry transient errors after roughly 5, 10, 20, and 40 seconds with jitter, then pause for operator inspection. Check desired state and generation immediately before each launch. A login prompt triggers a login-required status and pauses retries. Test a network loss and a stop during backoff. Inspect the event history to verify that a later successful join retains the previous loss and its timestamp.

## Stage 4 — Limit resources and establish capacity

1. Benchmark one account through cold launch, login, join, settled gameplay, and an input action in the target experience. Sample cgroup CPU usage and throttling, memory current/peak and OOM events, host memory pressure, GPU utilization and VRAM where available, and p95 join and action latency. Capture host idle usage and repeat runs under the same place and client version.
2. Add baseline and density profiles. Tune one variable at a time: off-screen output size, supported graphics-quality or frame-rate settings, CPU weight under contention, CPU quota if needed, and memory limits. Apply memory pressure control before a hard maximum and reserve burst capacity for joining. Confirm limits cover the client and its helpers. GPU accounting and control are driver-specific; treat measured GPU saturation as a host admission constraint. [systemd resource controls](https://www.freedesktop.org/software/systemd/man/latest/systemd.resource-control.html)
3. Stagger cold starts. Increase concurrency one account at a time through the first failing level. At each level run the same join/action workload, record p95 latency and session losses, then repeat with one extra cold launch during steady state. Compare shared-GPU use with the single-client baseline and flag software rendering.
4. Set a per-host admission limit from the highest **repeatedly passing** level, with explicit headroom for the OS and recovery. Queue excess accounts and show the limiting resource. If a profile causes throttling, OOM kills, or missed actions, revert it and lower admission before retrying.

**Proposed acceptance targets:** At the advertised capacity, complete a two-hour soak with zero OOM kills and zero unexplained disconnects, p95 join time below twice the single-account baseline, and p95 acknowledgement of the chosen test action under two seconds. Use the validated interaction from Stage 5 for the long soak. Publish measured hardware, experience, settings, and maximum passing concurrency alongside the result.

### Measurement and tuning tasks

**4a. Collect comparable samples.** Implement `scripts/bench` with a run ID, profile, account count, and sampling interval. Start with five-second samples from the worker cgroup and host. Write rows with timestamp, account, phase, CPU usage delta, throttled time delta, current memory, OOM counter delta, available host memory, and available GPU metrics. Record units in column names. Mark unavailable GPU readings as missing. Keep separate event rows for launch requested, join confirmed, action sent, and action observed. Calculate latencies from matched events and count missing completions as failures. Capture host idle usage first, then one cold launch and a settled session. Collect repeated joins before reporting a percentile and include the sample count.

**4b. Find the sustainable count after 5b passes.** Start with the baseline settings, change one control, and repeat the same workload. Implement admission in `internal/supervisor` so queued and launching workers both have explicit states and an admitted launch reserves capacity before starting. Release that reservation on failed startup or confirmed stop. At the first failing concurrency, inspect which metric changed: rising throttled time suggests a CPU limit, OOM events indicate memory exhaustion, and rising action latency with GPU saturation suggests rendering pressure. Repeat the previous passing count twice, including a replacement launch. Save results in `docs/capacity.md` with columns for host, runtime, profile, accounts, join/action p95 and sample counts, losses, OOMs, and limiting resource. Use the two-hour soak to confirm the selected production limit.

## Stage 5 — Interact with the game and verify idle behavior

Roblox documents automatic disconnection after at least 20 minutes of inactivity. Its client-side Idled event reports idle time and stops firing when activity resumes. Whether an action delivered through an off-screen compositor registers as activity in a particular live client needs an end-to-end test. [Roblox Player.Idled](https://create.roblox.com/docs/reference/engine/classes/Player#Idled)

1. Implement a manual action first. In a test place with a clear landing area, deliver a bounded jump press/release to one account's game surface. Confirm the character jumps through an independent observation, then repeat with two accounts and verify only the intended character moves. Refuse delivery when focus belongs to login, chat, a menu, or an unknown surface.
2. Add an opt-in per-account activity schedule with a named action, interval, and place ID. Start with one jump every ten minutes as a test hypothesis. Arm only after a confirmed join to the configured place. Pause on stale presence, focus loss, teleport, or disconnect. Cancel pending inputs on stop and avoid replaying overdue actions after suspension.
3. In an owned test place, record idle notifications, observed jumps, and server membership. Run two accounts side by side for 60 minutes, one scheduled and one idle. Swap their roles on a second run. Record whether the idle control disconnects, whether activity resets the idle signal, and whether the active account stays in the same server continuously. Disable automatic rejoin for this experiment.
4. Repeat at the proposed density limit and in the intended experience where observations are available. If input is delivered but the client still times out, report the result and keep recovery as a separate capability. If the control also stays connected, repeat before attributing the outcome to the schedule.

**Exit test:** The control exhibits the expected idle behavior, the scheduled account remains continuously joined across multiple idle windows in both role assignments, and the second account receives no stray input. Report support per tested runtime, experience, and action.

### Interaction tasks

**5a. Implement one observable action.** In `internal/interaction`, resolve the requested account and generation to the private worker endpoint. Let that worker verify the focused game surface and the observer's current place before issuing the jump. Return separate outcomes for refused, sent, observed, and unconfirmed. In an owned test place an observation can be the character entering the jumping state with the expected user ID during the action window. Allow only one outstanding action per account so acknowledgements can be matched. Test focus loss between press and release and worker cancellation while a key is down. Verify the next action starts with the key released.

**5b. Add scheduling only after a manual jump passes.** Persist enabled, action, interval, and allowed place per account. Expose configuration through `rbxctl activity enable alice --place 12345 --action jump --interval 10m` and `rbxctl activity disable alice`. Give status the next due time and last result. Use a fake clock to test enable, disable, restart, overdue work, and a teleport immediately before dispatch. During the live role-swap experiment record timestamps, account, role, first idle signal, each observed action, disconnect time, and server job ID. The idle control receives no operator or scheduled input during the observation window. If either account rejoins, mark that run interrupted and repeat it.

## Stage 6 — Package and operate

Ship the CLI and supervisor, versioned worker image recipe, systemd unit, example configuration, and a short runbook for provisioning, login renewal, resource profiles, and recovery. Test installation on a clean host. Keep runtime upgrades reversible where client compatibility permits. Validate a new image with one test account before moving other accounts. Back up supervisor metadata separately from sensitive profiles and exercise restoration with a stopped test account.

**Release check:** From a fresh install, enroll two accounts, start them from SSH, close the operator connection, observe membership and scheduled actions through the soak, stop one account, and reboot the host. Verify desired-state recovery, isolation, measured resource limits, and the reason for every session end. Publish outstanding limitations about hardware, third-party experience visibility, or client updates with the tested configuration.

### Delivery tasks

**6a. Make setup repeatable.** Put the user service in `deploy/systemd/` and the tested operator commands in `README.md`. Document the actual image build, service installation, GPU access, first login, enable/disable activity, and status checks from a clean run. Show a minimal status example with worker state and evidence age. Keep installation and profile removal separate so upgrades preserve login data.

**6b. Run the release rehearsal.** Use two disposable test profiles and the measured resource configuration. Record each release check above as passed, failed, or pending with its evidence. Include a deliberate daemon restart and confirm that queued, running, and stopped accounts reconcile correctly. Exercise a runtime update on one account and verify the other account's membership before extending it. Publish capacity only for configurations that completed the soak.

## Handoff format

End each work item with four lines so another agent can resume from the result.

```text
Item and outcome: <ID> <passed | failed | pending>
Changed: <paths and behavior>
Verified: <command or live procedure, environment, observed result>
Next: <item ID and first action, or exact missing prerequisite>
```

For example, a successful local race test can close the local part of 2b. The same handoff should still mark live container adoption pending until someone has restarted the daemon with an actual account running.
