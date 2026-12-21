# brocli

Run Roblox Web Play for multiple accounts on Linux. Each account has its own
cookies and browser storage. Sessions run in the background by default.

![brocli dashboard showing three sample accounts and resource usage](docs/images/dashboard.png)

## Quick start

Install Go 1.26 or later and Chrome or Chromium. Run these commands as a
regular user on a desktop with a graphical display.

```sh
go build -o brocli ./cmd/brocli
./brocli login alice
./brocli
```

Sign in through the browser window. `alice` is a local label for the account.
Repeat `login` with a different label for each additional account.

**Keep token files private.** Each `~/.config/brocli/<name>.token` file
contains a Roblox session cookie. Treat it like a password.

![Account picker with Alice and Bob marked for launch](docs/images/picker.png)

1. Use ↑/↓ to select an account. Mark multiple accounts with Space, then press Enter.
2. Press Tab to choose a favorite, username, place ID, or user ID. Enter or select the destination and press Enter to launch.
3. In the dashboard, press `a` to add accounts, `w` to watch, `x` to stop a session, or `q` to close all sessions.

Every 15 minutes, brocli tries to click the center of the viewport
if it hits a game canvas. This can activate in-game controls.

## Common commands

Replace the example IDs with your own. Pass a folder to pick accounts or
a file to launch immediately.

```sh
# Save a favorite and open the account picker for that place
./brocli --favorite 123456789
./brocli 123456789 ~/.config/brocli/

# Join a player by user ID in a visible browser
./brocli --headed --user 123456 ~/.config/brocli/alice.token

# Check WebGPU without signing in
./brocli --check-gpu
```

To launch a group, list one `.token` path per line in a `.tokens` file.
Relative paths start in the group file's folder.

See [Joining servers](JOINING.md) for VIP links and player joins, or the
[reference](REFERENCE.md) for dashboard controls, actions, logs, Docker,
and GPU troubleshooting.
