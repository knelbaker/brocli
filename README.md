# brocli

Open Roblox Web Play in a temporary headless browser on Linux.

```sh
brocli <placeid> <token-file>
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
