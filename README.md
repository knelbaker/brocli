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
in the foreground until you press Ctrl+C. The startup message confirms a
page load only. Roblox may still require sign-in or deny access to the game.
