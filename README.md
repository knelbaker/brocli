# brocli

Open Roblox Web Play in an isolated browser context for each account on Linux.

```sh
brocli
brocli [--headed] [--full-speed] [--stats] [--no-tui] [--vip-server-url <url>] <place-id> [file-or-directory]
brocli [--headed] [--full-speed] [--stats] [--no-tui] --user <user-id> [file-or-directory]
brocli --favorite <place-id>
brocli login [--dir <folder>] [--force] <name>
```

Install Chrome or Chromium and run as a regular user. To build from source
with Go 1.25 or later, run `go build -o brocli ./cmd/brocli`.

Run `brocli` to choose accounts. The spawn screen opens on **Favorite games**.
Use ←/→ or Tab to switch to **Join by username**, **Join by place ID**, or
**Join by user ID**. Type the ID or exact Roblox
username, or use ↑/↓ to select a favorite. Press Enter to launch. Open the picker again with `a` to send
other accounts to another destination. Restarting a session with `s` uses its
chosen destination.

Save a place with `brocli --favorite 123456789`. **Favorite games** looks up
place names using the first selected account. Each ID is saved once. Remove
a favorite by deleting its line in `~/.config/brocli/favorites.txt`.
Switch back to **Favorite games** to reload the list.

The dashboard opens by default. With just a destination, choose accounts
from the current directory. Pass a directory to browse it, or pass a file
to launch its accounts immediately. Use `--no-tui` with a file for plain
log output. The explicit `--tui` flag still works.

### Accounts and groups

Save each account's raw `.ROBLOSECURITY` cookie value in its own private
`.token` file outside the repository. Omit the cookie name and quotes.
Use accounts you control and treat the files like passwords.
To have brocli sign in and write the file for you, use
[`brocli login`](#sign-in-with-brocli-login).

To launch a group, put one `.token` path per line in a `.tokens` file.
For example, `~/.config/brocli/team.tokens` might contain

```text
alice.token
bob.token
extra/charlie.token
```

Paths are relative to the group file's directory unless absolute.
Blank lines and lines starting with `#` are ignored. Groups cannot
include other groups. The whole list is validated before launch.
Repeated tokens in a group are launched once. Older raw multi-account
files can still be passed explicitly under a name such as `accounts.txt`.

```sh
chmod 600 ~/.config/brocli/*.token
./brocli 123456789
./brocli 123456789 ~/.config/brocli/
./brocli 123456789 ~/.config/brocli/team.tokens
./brocli --headed --user 123456 ~/.config/brocli/alice.token
./brocli --headed --vip-server-url 'https://www.roblox.com/share?code=YOUR_CODE&type=Server' 15532962292 ~/.config/brocli/alice.token
```

Each session has separate cookies and storage. For player and share-link
lookups, each session uses its own account to resolve the destination before
opening the full Web Play URL. Up to two accounts start at a time. Each startup slot
opens again after the page load and any WebGPU check, or on failure.
All loaded sessions continue running together. With multiple accounts, messages include the file line number.
A resolution failure affects only that account. Press Ctrl+C to close all
remaining browsers. After loading the page, each session
uses the same token to look up the Roblox username and requested place name.
If a lookup fails, it prints a diagnostic and keeps the browser open.
These details do not confirm an in-game join or track teleports.

Every 15 minutes after a successful page load, each session attempts a left
click to prevent idle disconnects. It clicks only when the center of the
Web Play viewport hits a canvas. This can activate in-game controls.

### Sign in with brocli login

```sh
./brocli login [--dir <folder>] [--force] <name>
```

This opens a visible Chrome or Chromium window on Roblox's sign-in page.
It needs a display. On Linux it stops with an error when neither `DISPLAY`
nor `WAYLAND_DISPLAY` is set. The window uses a fresh temporary profile
and none of the graphics or WebGPU flags that game sessions get.
Sign in as usual. About once a second brocli reads the browser's cookies and checks
any `.ROBLOSECURITY` cookie against Roblox's authenticated-user endpoint.
The last value Roblox answered with HTTP 401 is not checked again. After
any other failed check, such as HTTP 429 or a server error, brocli does
not ask again until a wait has passed, also for a new cookie value. The
wait starts at 2 seconds, doubles after each such failure up to a minute,
and is never shorter than the `Retry-After` header.
When Roblox accepts it, brocli saves the token, prints
`Signed in as <username>. Saved <path>` and closes the window.

The file is `~/.config/brocli/<name>.token`, or `<name>.token` in the
`--dir` folder. A trailing `.token` on `<name>` is dropped, and the name
cannot contain a path separator. brocli creates a missing folder with
mode 0700 and writes the file with mode 0600, through a temporary file in
the same folder. If the file already exists, brocli stops before opening
the browser. Without `--force` it also never replaces a file that appears
while you sign in. Pass `--force` to replace it. If saving fails, the
message includes the operating system's reason.

brocli never prints the cookie and never signs the account out. It gives
up after 10 minutes and saves nothing.

The picker opens the current folder when you give only a place ID, so
pass the token folder to the launcher:

```sh
./brocli 123456789 ~/.config/brocli
```

## Resource use

Headless sessions default to a 320×180 viewport. Web Play window animation
callbacks target 15 FPS until the document loads, 5 FPS for the first
minute after load, then 2 FPS. Navigation restarts this schedule. It
doesn't depend on in-game activity. Low-power Web Play pages also let a
`MessageChannel` made in the page deliver at most once every 16 ms:
messages posted in between wait and then arrive together, in order, until
one of its ports is seen being handed off. This caps the web client's main
loop at about 60 turns a second, also while watched. Loops on
`window.postMessage`, timers, or a new channel per turn are not capped.
A port handed off through a window the cap does not run in, such as a
cross-origin frame or a popup, loses the messages still waiting on it,
and a waiting message is copied when posted, so very large messages cost
about twice as much to post. Messages still waiting when the receiving
port closes or its frame unloads are dropped. Across several measured
sessions of one account on one place this cut the browser from about
1.45 cores to between 0.3 and 0.5; it is not a promise for other places.
Low-power launches also disable audio
input and output, speech APIs, print preview and domain reliability reporting. Rendering in workers or on independent timers may
continue at a higher rate. If loading, gameplay, or the keepalive click
has trouble, use `--full-speed` to restore the browser's normal viewport
and animation rate. Visible windows (`--headed`) already use those settings.

```sh
./brocli --full-speed 123456789 ~/.config/brocli/team.tokens
```

Software rendering remains available. Check CPU, RAM and GPU usage as
you add accounts, especially if you see a software rendering warning.
By default up to five headless accounts share a browser. Each gets its
own temporary context, window and keepalive timer. Accounts using a
different graphics backend start in a separate group. A browser crash
can end all sessions in its group. Both `--full-speed` and `--headed`
use one browser per account.

### Live dashboard

```sh
./brocli 123456789 ~/.config/brocli/
```

Use an interactive terminal with `stty` and at least 56 columns by 10 rows.
Move with ↑/↓ or `k`/`j`, jump to the first or last account with `g`/`G`,
and press `q` or Ctrl+C to close all sessions. With both `--tui` and
`--stats`, the dashboard takes precedence and disables FPS sampling.

The picker shows each account's Roblox username alongside its filename.
Opening a directory starts background lookups for individual `.token`
files using Roblox's authenticated user endpoint. Successful results
are cached in memory until you quit. Groups and folders show their names.
Press `r` to retry unavailable names.

An account whose lookup Roblox answers with HTTP 401 shows **Expired**
in the picker. Launching it from the picker is refused with
`session expired, launch refused`, and nothing starts. The check uses
lookup results already held. Group members are not looked up beforehand.
A group skips only the members whose lookup has answered 401 and launches
the rest. The picker stays open and names what it skipped, for example
`skipped 1 expired: bob.token`.
Accounts passed on the command line are not checked.

In the picker, use ↑/↓ or `k`/`j` to select a file or folder. Press
Space to mark accounts or groups, then Enter to launch all marked entries. Enter
on an unmarked file launches it; Enter on an unmarked folder opens it. Backspace moves
up a directory, `r` refreshes the list and Esc returns to the dashboard
when it has accounts.

| Dashboard key | Action |
| --- | --- |
| `a` | Open the picker to spawn more accounts or groups. |
| `x` | Stop the selected session or cancel its launch. Other windows sharing Chromium stay open. |
| `s` | Start a stopped account or retry a failed one with the original launch options. |
| `r` | Retry an unresolved username for the selected account without restarting it. |
| `e` | Open the action menu. Enter runs an action on the selected account; `*` runs it on every running account. |
| `c` | Cancel the selected account's running action. Held keys are released. |
| `w` | Watch the selected running session in a browser. Press it on the watched session to stop, or on another running session to switch. See [Watching a session](#watching-a-session). |

### Actions

An action is a JavaScript file in `~/.config/brocli/actions/` (or the
directory given with `--actions DIR`). The file name, without `.js`, is the
action's name; a file larger than 16 MiB is skipped. brocli runs it inside the account's Web Play tab, so it has
the DOM, the game `<canvas>`, `requestAnimationFrame`, `setTimeout`,
`dispatchEvent` and the rest of browser JavaScript. The file is the body of
an async function, so `await` works at the top level, and the variable
`canvas` holds the game's `<canvas>` element (or `null` if the page has
none) when the script starts.

`canvas` is the same DOM node the game draws on, so DOM-level work is shared
with the page: its size and style, `getBoundingClientRect()`, events you
dispatch on it, and elements you add around it, such as an overlay. JavaScript
properties you set on it are not: each world has its own view of a node, so
the game won't see `canvas.myFlag`. To read its pixels, use `screenshot()`.

These helpers are predefined. They dispatch ordinary DOM events (`isTrusted`
is `false`) to the focused element, or the game canvas when nothing is
focused; you can also dispatch your own.

| Helper | Does |
| --- | --- |
| `await wait(ms)` | Pause. |
| `press(key, ...)` | Tap each key in turn. |
| `down(key)`, `up(key)` | Press or release a key. Keys still held when the script ends are released. |
| `await hold(key, ms)` | `down`, `wait`, `up`. |
| `click()` | Left-click the centre of the window. |
| `click(x, y, button)` | Click at CSS pixels from the top left. `button` is `"left"` (default), `"middle"` or `"right"`. |
| `type(text)` | Send key events for each character. |
| `size()` | `{width, height}` of the window in CSS pixels. |
| `await screenshot()` | Copy the game canvas once: `{width, height, canvas, pixel(x, y)}`. `pixel` returns `{r, g, b, a}`; `canvas` is the copy as an `OffscreenCanvas`. |
| `await pixel(x, y)` | `{r, g, b, a}` at one point, from a fresh copy. |
| `log(value, ...)` | Show a line next to the action in the dashboard. |

```js
// farm.js: walk until the pixel at (40, 20) turns green, then jump.
click();                          // focus the game
for (let round = 1; ; round++) {
  await hold("w", 800);
  const { r, g } = await pixel(40, 20);
  log("round", round, "rgb", r, g);
  if (g > 200 && r < 80) break;
  await wait(250);
}
press("space");
```

Keys are letters, digits, punctuation, `space`, `enter`, `tab`, `escape`,
`backspace`, `shift`, `ctrl`, `alt`, `up`, `down`, `left`, `right` and
`f1`–`f12`, or an object such as `{key: "q", code: "KeyQ", keyCode: 81}`.
Events carry `key`, `code`, `keyCode` and the held Shift/Ctrl/Alt state.
Clicks send `pointermove`, `pointerdown`, `mousedown`, `pointerup`,
`mouseup` and `click` (or `contextmenu`) to the element under the point.

Read the canvas through `screenshot()` or `pixel()`: Roblox draws with
WebGPU, and a WebGPU canvas reads back blank outside an animation frame.
Coordinates are the window's CSS pixels, the same as `click`. The default
low-power window is 320×180; `--headed` and `--full-speed` windows are
larger, so use `size()` if you switch between them.

Each run gets its own isolated world, the mechanism browser extensions use:
the script shares the page's DOM but not its JavaScript globals, so the
game cannot see the helpers or the script's variables. Scripts only run on
`play.roblox.com`. An account runs one action at a time; its status shows
`▶ name` and the detail line shows the latest `log`. Errors, including
syntax errors, end the script and show the message with its file and line.
Pressing `c` or stopping the account cancels the script: pending `wait` and
`hold` calls reject and held keys are released. A loop that never awaits
blocks the page itself and can't be cancelled, so put an `await wait(...)`
in long loops. Reloading or leaving the page stops the script. The menu
reloads the directory each time it opens.

Launching overlapping groups skips active tokens and restarts stopped
ones. Each account has its own row. The dashboard stays open when the
last account stops. Stopping an account leaves its file untouched.

For the full layout, use a UTF-8 terminal with 256 colors and at least
76 columns. The Host graph shows the last 24 CPU readings, oldest on the
left. The bars beside Busy show each page’s activity. Narrower windows
keep the numeric readings.

The header shows the selected account’s WebGPU adapter.
On NVIDIA adapters, terminals
at least 76 columns wide also show the Linux driver version when available.

Rows show the account filename until the username is available.
Resource readings refresh about every two seconds.

While the game loads, a session follows the `[LIFECYCLE]` lines the Web
Play client writes to the page console:

- **Loading**: the browser is opening and Web Play is starting. No
  lifecycle line has arrived yet.
- **Joining**: `ugcGameLuaWillStart` before the first join. Game scripts
  are starting.
- **Joined**: `joinGameSucceeded`. The first join worked; the loading
  screen is still up. Roblox prints this once per session.
- **Teleporting**: `ugcGameLuaWillStart` after the first join, which
  means a teleport.

`defaultLoadingScreenRemoved placeId=N` means the game is rendering: the
session is ready and shows **In Game** followed by the place name when
available. The status follows teleports, and a `--user` session shows the
place it actually joined. If no lifecycle line arrives within 3 minutes of
starting, brocli treats the loaded page as ready anyway. Lines logged by a
Web Worker count too: Chrome forwards them to the page.

### Console logs

Every console message brocli receives from an account's tab is appended to
`logs/<account>.log` in the directory you run brocli from (`--logs DIR`
changes the directory, `--logs ""` turns it off; `logs/` is in
`.gitignore`). That covers `console.*` calls from the page, uncaught
exceptions, and browser log entries such as network errors and worker
output. Each session starts with a `=== session started` header, and each
line reads:

```
2026-12-20 22:29:01.866 info     [worker worker.js]   [LIFECYCLE] ugcGameLuaWillStart
```

time, level, source (`page`, `page network`, `worker <file>` and so on),
then the message.

A ready session shows one of these statuses:

- **In Game: <place name>** appears when
  the game reports it is ready (Running) or Roblox's presence data later
  confirms the account is in a game (In game); the status column widens to
  fit, taking room from the names and then the activity bar.
- **Not in game**: presence says it is not, under the rules below.
- **Signed out**: the tab went to a roblox.com sign-in page.
- **Challenge**: the tab went to a roblox.com challenge page.

Running, In game and Not in game all count as running in the header and
for actions, and keep the anti-idle clicks. A teleport moves the row to
Teleporting and then Running; the next presence answer restores In game. Signed out and Challenge come
from the page address, not from presence: the first path segment, after
an optional locale such as `de` or `en-us`, is `login` or `challenge`, in
any case. They stop the clicks, the presence polls and any running
action, count as failed and stay until you stop the session, also when
you quit. A headless session also ends. A visible window stays open, but
the row does not recover after that: restart the session, or save the
account again with `brocli login`, because signing in inside that window
does not update the token file. Plain-log runs watch the page the same way, and a
`--no-tui --headed` window that reached either page still counts as failed
in the exit message and exit code after Ctrl+C. A tab crash ends any session as **Failed**, with
`Tab crashed` in the detail line.

Each dashboard session looks up its user ID with its own cookie. From
the page load it then sends one presence request a minute with that
same cookie. Only the first one, or one after Roblox replaced its CSRF
token, is sent twice: once to fetch the token and once with it. A Running row becomes In game when presence reports a game.
It becomes Not in game when presence has put it in game before and two
answers in a row say it is not, or when it was never in game and an
answer 3 minutes or more after the load says it is not. A later in-game
answer returns the row to In game. Failed requests and rate limits count
toward neither rule. After an HTTP 429 the wait between requests doubles,
up to 10 minutes, and is never shorter than the `Retry-After` header. The
next successful answer resets it to a minute. A failed user ID lookup
backs off the same way. Plain-log runs have no rows and do not poll.

Whether Web Play sessions appear as in game in Roblox's presence data
has not yet been checked with a real account. If they do not, rows read
Not in game from 3 minutes after the load. The `pollPresence` constant in
`internal/browser/status.go` is the switch. With it set to `false` and brocli
rebuilt, rows stay Running.

- **ANTI-AFK** counts down in minutes and seconds to each running
  account’s next scheduled click attempt. It turns gold in the final
  minute and resets every 15 minutes. Below 65 columns, the selected
  browser PID appears only in the detail line.
- **Busy** measures the fraction of the interval spent on page tasks.
  **JS MiB** shows the page's used JavaScript heap. These page metrics
  exclude some work and memory, including browser overhead.
- The selected row shows its browser's CPU and summed RSS below the
  table. Accounts with the same PID share those resources. **Browser
  total** counts each browser once, with one busy core equal to 100%.
- **Host** covers all applications. GPU readings require `nvidia-smi`.
  Missing readings and rates waiting for a second sample show as `n/a`.

### Watching a session

Press `w` on a running session to watch it. The first press starts a
page on `127.0.0.1` at port 6081, or the next free port up to 6100. The
dashboard shows `Watching <account> at http://localhost:<port>/`. Open
that address in a browser on the same machine. The page shows a live
screencast of the session's tab, at most 960×540. It is view only: it
has no controls and sends no input to the session.

One session is watched at a time. Press `w` on another running session
to switch, or on the watched session to stop. A session that is not
running cannot be watched. When watching stops, ends or switches, the
page reloads within a few seconds. The footer lists `w watch` when the
terminal is wide enough to show it next to `q quit`.

A low-power session with the 320×180 viewport changes while watched. Its
viewport becomes 960×540 and its animation callbacks run at 15 FPS. Both
return to the low-power settings when watching stops. Switching or
stopping a watch can pause the dashboard's keys for a few seconds while
the previous session returns to low-power mode. If that fails, the
dashboard says the session may still be at watch size until the next
`w`; watching that session again puts it back when you stop. A session at any
other viewport, such as one started with `--headed` or `--full-speed`,
is streamed unchanged. Sessions that are not watched are not touched.

The page answers only requests addressed to `localhost`, `127.0.0.1` or
`[::1]`. Any other host name, or a request whose `Origin` names another
host, gets HTTP 403. In the dev container the port is not published to
the host.

### Periodic reports

Use `--stats` with a file for plain text reports every 10 seconds.

```sh
./brocli --stats 123456789 ~/.config/brocli/team.tokens
```

The report counts loaded sessions and browser instances. Reports do not
poll presence, so a loaded page does not confirm an in-game join. CPU and RAM come from Linux /proc.
GPU utilization and VRAM are reported per device when nvidia-smi is
available. These measurements include other applications on the host.
Missing metrics show as n/a.

Each browser report includes its process ID, loaded sessions, CPU usage
and summed resident memory across Chromium processes. CPU usage starts
on the second sample and counts one busy core as 100%. Summed RSS can
count shared pages more than once. Use the host RAM reading to check
remaining capacity.

With `--stats`, each browser rotates through its loaded sessions, sampling
one window for two seconds per report. The compositor FPS estimate counts
updates delivered by Chromium, including changes from workers. Static
scenes and dropped frames may lower the reading. This cannot measure
game simulation speed. Sampling adds some overhead. Tiny 16×9 or smaller
frames are counted locally and discarded without saving them.

### Multiple NVIDIA GPUs

With more than five accounts and multiple NVIDIA GPUs on Linux, new
low-power browser groups request alternating PCI devices through
[Mesa's DRI_PRIME setting](https://docs.mesa3d.org/envvars.html#envvar-DRI_PRIME).
The startup log pairs each browser PID with its requested GPU. Actual
placement depends on the Vulkan stack. A browser may use multiple cards.
Compare the per-device readings under load. Explicit driver preferences
such as `DRI_PRIME`, automatic Chromium backend selection
(`BROCLI_VULKAN_ANGLE=0`) and SwiftShader skip this rotation.

To test grouping and canvas input on a local page without credentials,
run `BROCLI_TEST_CHROME="$(command -v chromium)" go test ./internal/browser ./internal/dashboard -run "TestSharedWindows|TestMeasureSharedBrowser" -count=1` with Chromium installed.

## Ubuntu development container

Start Docker Desktop or Docker Engine with Compose v2. From the repository root run

```sh
docker compose up -d --build --wait dev
```

Open [noVNC](http://127.0.0.1:6080/) and click **Connect**.
Anyone who can reach port 6080 can control the desktop without a password.
Keep the host port bound to loopback and avoid forwarding it.

Open Chromium from the XFCE applications menu or press Alt+F2 and enter
`chromium`. You can disconnect and reconnect without closing the desktop.
Stopping the container ends the session. To use a shell on the same display,
run `docker compose exec dev bash` from the host. The launcher's `--headed`
option opens windows there. Headless commands remain available.

To save a token from the container, build the launcher there with
`go build -o brocli ./cmd/brocli`, then run
`docker compose exec dev ./brocli login <name>` from the host. The
sign-in window opens on the noVNC desktop. The default folder lives
inside the container and goes when it is removed. Pass `--dir` with a
folder that outlives the container. The compose file mounts only the
repository and the Go caches, so add a mount for it, and keep it outside
the checkout.

Alternatively, open this folder in VS Code and select **Dev Containers: Reopen in Container**.
Both workflows use the same non-root Ubuntu 24.04 service. It stays up after
VS Code closes. Run `docker compose down` on the host to stop it. Go modules
and build caches persist in named volumes.

Inside the container, check Go and Chromium without signing into Roblox.

```sh
go test ./...
go build -o /tmp/brocli ./cmd/brocli
chromium --headless --dump-dom 'data:text/html,<p>ready</p>'
```

The repository is mounted read-write, including ignored files. Keep credentials
outside the checkout. The image build excludes the workspace contents.
For a virtual display, prefix a command with `xvfb-run -a`. This does not
open a desktop window on the host. Mesa Vulkan is installed, but hardware
acceleration and WebGPU availability depend on the Docker host.

The container uses [Playwright's Ubuntu browser image](https://playwright.dev/docs/docker)
and the [Moby default seccomp profile](https://github.com/moby/profiles/blob/main/seccomp/default.json)
with Playwright's extra namespace rules for Chromium's sandbox.

## Inspect a launch

From a terminal on your Linux desktop, run

```sh
./brocli --headed 78793186308172 ~/.config/brocli/account.token
```

This opens a visible browser using the same cookie and start URL. The
window stays open even if navigation times out or returns an HTTP error.
Check for redirects, sign-in prompts, or a Play button. Press F12 to inspect
the Console. Avoid sharing cookies, request headers, or full redirect URLs.
An SSH session without a graphical display cannot show the window.

Headed mode first visits the authenticated-user endpoint in Chromium.
Compare `Browser account` with `Username` from the separate Go request.
The terminal reports top-level navigations, HTTP errors from
Roblox hosts, and changes to the Chromium GPU process ID. Repeated navigation
can indicate a reload loop. A GPU process restart can indicate a driver issue.
An HTTP error may come from an unrelated resource, so check the timing against
the failure in the window.

## WebGPU

Native macOS launches use Chromium's automatic graphics backend selection
by default. On macOS, run `./brocli --headed --check-gpu` to check
WebGPU without an account. If you previously set `BROCLI_VULKAN_ANGLE`, unset
it to use the platform default, or set it to `0` for automatic selection.

### Linux backends

Run `./brocli --check-gpu` to test WebGPU on a local page without a token.
It tries the headless default (`gles`), Vulkan (`1`), native Vulkan (`native`),
Vulkan with surface support (`surface`), automatic selection (`0`), then
SwiftShader. It stops at the first usable device and prints the
`BROCLI_VULKAN_ANGLE` setting to use. It does not change your defaults.

Headless launches default to the OpenGL ES WebGPU compatibility backend
over Vulkan ANGLE. Set `BROCLI_VULKAN_ANGLE=gles` to test it alone. This
experimental mode depends on browser support and can expose fewer features.
Failed local probes also try to list Dawn adapters from `chrome://gpu`.

To test Vulkan WebGPU with Chromium's GL compositor on Linux, run
`BROCLI_VULKAN_ANGLE=interop ./brocli --check-gpu`. This opt-in test runs
only that configuration. It requests experimental GL interoperability,
which depends on Chromium build support. Failed local tests also include
selected GPU warnings from the DevTools console.

If every headless configuration fails, compare the headed browser with
`./brocli --headed --check-gpu`. On a host without a display, run
`xvfb-run -a ./brocli --headed --check-gpu` with Xvfb and xauth installed.
This checks device creation even though normal headed sessions skip the
probe. Failed tests print selected Chromium GPU messages. The diagnostic
also reports inaccessible Linux render nodes.

Both modes use Vulkan for ANGLE by default. An explicit `BROCLI_VULKAN_ANGLE`
also applies to visible windows; unset, they get only Vulkan ANGLE.
Set `BROCLI_VULKAN_ANGLE=1`
to restore the previous headless Vulkan configuration without a display surface.
Set `BROCLI_VULKAN_ANGLE=0` for Chromium's automatic backend selection.
With `BROCLI_VULKAN_ANGLE` unset, headless sessions prefer hardware, including
integrated GPUs. If Chromium already provides a working software adapter,
brocli keeps it. If adapter or device creation fails, only that session
restarts once with SwiftShader and reloads the page. Software rendering can
increase CPU usage. Set `BROCLI_VULKAN_ANGLE=gles` to require hardware or
`BROCLI_VULKAN_ANGLE=swiftshader` to start directly on the CPU.

Experimental WebGPU is enabled by default and can bypass Chromium's adapter
blocklist. Set `BROCLI_UNSAFE_WEBGPU=0` to disable the experimental flag.

Headed mode leaves WebGPU device creation to Web Play. Check **Graphics
Feature Status** and **Problems Detected** in `chrome://gpu` in the same
window if rendering fails.

After the page loads in headless mode, brocli creates and releases a
temporary WebGPU device. `WebGPU: ready` confirms device creation. It does
not verify hardware acceleration or that Roblox selected WebGPU. If the
check fails or times out, brocli prints the headless GL renderer and GPU
feature status when available, then exits with an error.


## Print a Web Play link

Add `--print-url` to print each account's Web Play URL and exit without
opening a browser. It takes the same destination arguments as a launch and
requires an account file. Errors go to stderr and return a nonzero exit code.

```sh
./brocli --print-url 1537690962 /path/to/accounts.token
./brocli --print-url --vip-server-url 'https://www.roblox.com/share?code=YOUR_CODE&type=Server' 15532962292 /path/to/accounts.token
./brocli --print-url --user 123456 /path/to/accounts.token
```

With several accounts, each line starts with `[line N]`. Follow URLs
(`--user`) are tied to the account that resolved them, so open each one only
in a browser signed in to that account. Keep VIP URLs private. Generating a
link does not guarantee Web Play access or server selection.
