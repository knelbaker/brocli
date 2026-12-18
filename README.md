# brocli

Open Roblox Web Play in a temporary headless browser on Linux.

```sh
brocli [--headed] <placeid> <token-file>
```

Install Chrome or Chromium and run as a regular user. To build from source
with Go 1.25 or later, run `go build -o brocli ./cmd/brocli`.

Save your own account's raw `.ROBLOSECURITY` cookie value in a private
plain text file outside the repository. Include only the value, without
the cookie name or quotes. A trailing newline is fine. Treat the file
like a password.

```sh
chmod 600 ~/.config/brocli/account.token
./brocli 123456789 ~/.config/brocli/account.token
```

Each invocation sets the session cookie in a fresh browser profile and opens
`https://play.roblox.com/games/start?placeId=<placeid>`. The command stays
in the foreground until you press Ctrl+C. After loading the page, brocli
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

## WebGPU on Linux

Both modes request GPU acceleration and Vulkan. Headless launches without
an X display also select Vulkan for ANGLE. After a successful page load,
brocli requests a WebGPU adapter and creates and releases a temporary device.
`WebGPU: ready` confirms device creation on that page. It does not verify
hardware acceleration or that Roblox selected WebGPU.

If WebGPU is unavailable, open `chrome://gpu` in a new tab of the same
headed browser. Check **Graphics Feature Status** and **Problems Detected**.
For Chromium builds that require experimental Linux WebGPU support, try

```sh
BROCLI_UNSAFE_WEBGPU=1 ./brocli --headed 78793186308172 ~/.config/brocli/account.token
```

This opt-in enables Chromium's experimental WebGPU flag for that launch.
It can bypass WebGPU adapter safety checks. Use only for troubleshooting.
