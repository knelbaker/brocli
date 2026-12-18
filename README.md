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

Headed mode first visits the authenticated-user endpoint in Chromium.
Compare `Browser account` with `Username` from the separate Go request.
The terminal reports top-level navigations, HTTP errors from
Roblox hosts, and changes to the Chromium GPU process ID. Repeated navigation
can indicate a reload loop. A GPU process restart can indicate a driver issue.
An HTTP error may come from an unrelated resource, so check the timing against
the failure in the window.

## WebGPU on Linux

Every launch requests GPU acceleration, Vulkan, and experimental WebGPU
(`--enable-unsafe-webgpu`). This can bypass Chromium's WebGPU adapter
blocklist for this browser instance. It does not change your regular browser
settings or install GPU drivers. To disable the experimental flag, use
`BROCLI_UNSAFE_WEBGPU=0 ./brocli 78793186308172 ~/.config/brocli/account.token`.

Headless launches without an X display also select Vulkan for ANGLE.
After a successful page load,
brocli requests a WebGPU adapter and creates and releases a temporary device.
`WebGPU: ready` confirms device creation on that page. It does not verify
hardware acceleration or that Roblox selected WebGPU.
If the device check fails or times out, headless mode exits with an error.
Headed mode reports the error and keeps the window open for inspection.

If WebGPU is unavailable, open `chrome://gpu` in a new tab of the same
headed browser. Check **Graphics Feature Status** and **Problems Detected**.
If no compatible adapter is available, check whether the same Linux user
can see a Vulkan device with `vulkaninfo --summary`.
If Chromium picks a fallback adapter, compare the same headed launch with
`BROCLI_VULKAN_ANGLE=1` to select Vulkan for ANGLE. This does not force a
specific WebGPU adapter. Compare the vendor shown on the WebGPU line.
