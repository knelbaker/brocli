# brocli

Open Roblox Web Play in a separate temporary browser for each account on Linux.

```sh
brocli [--headed] <placeid> <token-file>
```

Install Chrome or Chromium and run as a regular user. To build from source
with Go 1.25 or later, run `go build -o brocli ./cmd/brocli`.

Save one raw `.ROBLOSECURITY` cookie value per line in a private text file
outside the repository. Use accounts you control. Omit the cookie name
and quotes. Single-token files still work. Blank lines are ignored.
Treat this file like a password.

```sh
chmod 600 ~/.config/brocli/accounts.token
./brocli 123456789 ~/.config/brocli/accounts.token
```

brocli checks the file format before launching any browsers. Each nonblank
line starts a separate Chrome instance with a fresh profile for the same
place. All instances start concurrently, so plan for their combined memory
and GPU use. With multiple accounts, messages include the file line number.
A browser failure leaves other sessions running. Press Ctrl+C to close all
remaining browsers. After loading the page, each session
uses the same token to look up the Roblox username and requested place name.
If a lookup fails, it prints a diagnostic and keeps the browser open.
These details do not confirm an in-game join or track teleports.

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

## WebGPU on Linux

Both modes request GPU acceleration and enable experimental WebGPU by
default. This can bypass Chromium's adapter blocklist. Set
`BROCLI_UNSAFE_WEBGPU=0` to disable the experimental flag.

Both modes use Vulkan for ANGLE by default, even when a display is
available. Set `BROCLI_VULKAN_ANGLE=0` to let Chromium choose the backend.

Headed mode leaves WebGPU device creation to Web Play. Check **Graphics
Feature Status** and **Problems Detected** in `chrome://gpu` in the same
window if rendering fails.

After the page loads in headless mode, brocli creates and releases a
temporary WebGPU device. `WebGPU: ready` confirms device creation. It does
not verify hardware acceleration or that Roblox selected WebGPU. If the
check fails or times out, brocli prints the headless GL renderer and GPU
feature status when available, then exits with an error.


## Resolve a Web Play link

From the repository root, supply a Place ID, a Place ID with a quoted VIP
invite, or a User ID. The command prints one URL and exits without opening
a browser. Errors go to stderr and return a nonzero exit code.

```sh
go run ./resolve 1537690962
go run ./resolve 15532962292 'https://www.roblox.com/share?code=YOUR_CODE&type=Server'
go run ./resolve --user 123456
go run ./resolve --token /path/to/account.token --user 123456
```

User lookups and share invites use `~/.config/brocli/account.token` by default.
Plain Place IDs and matching Roblox game links containing
`privateServerLinkCode` work offline. A user lookup requires Roblox to show
your account the player's current place and server. Keep VIP URLs private.
Generating a link does not guarantee Web Play access or server selection.
