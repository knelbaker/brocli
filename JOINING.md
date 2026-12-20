# Joining Roblox servers with brocli

`./brocli` resolves a Place ID, a Place ID with a VIP invite, or a User ID and opens the resulting Web Play URL for each account. `go run ./resolve` prints the URL for manual use. Passing only the Place ID to the launcher selects the place without a specific server.

Use a Place ID for the destination, a User ID for a player, and a Job ID for one running server. A universe ID, a numeric VIP server ID, and an invitation code serve different purposes.

## Launch a place directly

Inside the Linux container, run the following for a place your account can use in Web Play.

```sh
./brocli --headed 73187757810357 /path/to/accounts.token
```

Each nonblank line in the account file starts a separate browser. Open [noVNC](http://127.0.0.1:6080/) to see the windows. Without `--headed`, the browsers run in the background.

To print a place URL without launching a browser, run this from the repository root.

```sh
go run ./resolve 73187757810357
```

## Use a resolved link

If you use the standalone resolver, open its complete output URL in a browser signed in to the intended Roblox account. In a headed brocli session, paste it into the address bar of that session's Chromium window.

The launcher uses each browser account for its own player or share-link lookup. The standalone resolver reads one account's raw session value from `~/.config/brocli/account.token` by default. To select another single-account file, put `--token /path/to/account.token` before the target arguments. Keep session files and private invitation URLs out of logs and version control.

### Join a friend or another visible player

```sh
./brocli --headed --user 123456 /path/to/accounts.token
go run ./resolve --user 123456
```

Replace `123456` with the player's numeric User ID. The resolver produces a follow URL like the one below. It does not copy the player's current server, so Roblox chooses the server through its normal follow routing.

```text
https://play.roblox.com/games/start?userId=123456&wasmJoinId=3f…
```

- WasmPlayer.js passes `userId` to the join service, and Roblox applies the player's join privacy settings at that point. If Roblox refuses the follow, the in-game error appears after the engine starts. brocli doesn't check presence or friendship first. This path is gated by the `FFlagWebClientDeepLinkLaunchParams` flag, which was on in production as of 2026-12-19.
- The play.roblox.com page shell needs a `wasmJoinId` for the **signed-in** account. Without one, it redirects to a www.roblox.com URL that returns 404. The value is `3f` followed by the first 16 hex digits of `SHA-256("wasm-hash-v1:<signed-in user ID>")`. The resolver reads that user ID from `users.roblox.com/v1/users/authenticated`. As a result, a resolved link only works in a browser signed in to the same account the resolver used.
- The URL has no `placeId`, so brocli skips the per-place playtest access override and the place-name lookup.

### Join a VIP server

Supply the destination Place ID and quote the complete invite so the shell preserves the query string.

```sh
./brocli --headed --vip-server-url 'https://www.roblox.com/share?code=YOUR_CODE&type=Server' 15532962292 /path/to/accounts.token
go run ./resolve 15532962292 'https://www.roblox.com/share?code=YOUR_CODE&type=Server'
```

The resolver asks Roblox to resolve the share invite and checks that the returned Place ID matches. It uses the resulting `privateServerLinkCode` in the Web Play URL. A game link that already contains that code can be converted offline.

```sh
go run ./resolve 15532962292 'https://www.roblox.com/games/15532962292?privateServerLinkCode=YOUR_LINK_CODE'
```

The browser account still needs access to the private server. Offline conversion does not validate membership or invite expiration.

### Target a specific running server

If you already know the Place ID and Job ID, use the URL format below. Replace both placeholders and open the link manually.

```text
https://play.roblox.com/games/start?placeId=PLACE_ID&gameInstanceId=JOB_ID
```

Neither command currently has a Job ID flag. This URL requests a specific instance. Whether Web Play honors the instance or VIP parameter remains unverified. A page load or a join script alone does not confirm which server you joined.

## Implementation reference

- [Launcher](cmd/brocli/main.go) resolves each account's destination and starts the browser sessions.
- [Resolver CLI](resolve/util.go) selects a game, VIP invite, or player lookup.
- [Player follow](resolve/helpers/user.go) builds the `userId` follow URL and its `wasmJoinId`.
- [VIP lookup](resolve/helpers/private.go) parses invites and checks the destination.
