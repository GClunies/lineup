# Review side pane browser

This page records the spike of GClunies/lineup#196. It compares 2 browsers for the PR side pane of a review Task or a QA Task:

- RexWeb 0.2.0 (GClunies/rexweb, commit `7fc0a47`). RexWeb draws a native WebKit view over the Rex pane.
- terminal-browser 0.16.7 (zenbu-labs/terminal-browser). It runs Chromium in Electron and sends the pixels to the pane with the kitty graphics protocol. Homebrew installed 0.16.7, not the 0.16.4 that the Issue names.

## Recommendation

Keep RexWeb in `reviewSide`. Give the pane `REX_SESSION`, set to the session ID of the Task's tab. That is the change of GClunies/lineup#207. Do not add terminal-browser.

```go
// wantSide passes r.SessionID.
func reviewSide(session, url string) []string {
	return []string{"env", "REX_SESSION=" + session, "sh", "-c", `...the same script...`, "side", url}
}
```

The reasons:

1. RexWeb uses about half the memory of terminal-browser for each pane.
2. RexWeb has the user's GitHub session. terminal-browser starts signed out, so a private PR needs a sign-in in each new profile.
3. Scrolling in terminal-browser is slow on the Mac. The user saw this in the pane.
4. RexWeb sends no telemetry. terminal-browser sends telemetry by default.
5. The load times are equal within the noise.

terminal-browser wins on 2 points:

- Its `action` CLI can click and type in a pane that is not on screen. RexWeb refuses clicks and typing in a hidden pane.
- Its pixels go through the terminal stream, so a Rex client that is not on this Mac can get them. RexWeb draws only on the Mac that runs it.

Neither point matters for the side pane today. The review Worker reads the PR with `gh` and does not drive the pane. The user reviews at the Mac.

## Results

| Check | RexWeb 0.2.0 | terminal-browser 0.16.7 |
|---|---|---|
| Pane open to the page `load` event | 3.4 s, 3.8 s, 5.7 s | 4.8 s, 5.1 s, 5.3 s |
| Navigation start to the page `load` event | 1.3 s to 2.2 s (7 runs) | 1.3 s to 2.3 s (4 runs) |
| Memory for 1 pane (phys footprint) | 173 to 263 MiB | 390 to 412 MiB |
| Rex on the Mac | The page, at desktop width, signed in | The page, at mobile width, signed out. Scrolling is slow. |
| Text in the pane's terminal grid | `rexweb · <url>` | None. The pane holds only images. |
| Rex on the phone, or a remote Rex client | Only the text `rexweb · <url>` can show. See "Remote clients". | The images can show if the client draws kitty graphics. See "Remote clients". |
| Agent control on a hidden pane | `snapshot`, `eval`, `nav`, `screenshot` work. `click` fails. | `snapshot`, `click`, `get url`, `screenshot` work. |
| Telemetry | None | PostHog, on by default |
| Install | `install.sh` builds from source | 136 MB Homebrew cask |

### How the numbers were measured

- The page was https://github.com/GClunies/lineup/pull/206, a public PR.
- Each run split a new pane in a separate Rex session, `spike-196`, with `rex split --focus=false`. The Rex window of that session was not on screen.
- "Pane open to load" is `performance.timeOrigin + loadEventEnd`, minus the time of the split. The page script read it through `rexweb eval` and `terminal-browser action -- eval`.
- Memory is the sum of `footprint` for the processes that each pane added. For RexWeb, that is `RexWeb`, `com.apple.WebKit.WebContent`, and `com.apple.WebKit.Networking`. For terminal-browser, that is `terminal-browser`, its 3 `Electron Helper` processes, `native-scroll-helper`, and `agent-browser`.
- The load average was 106 to 141 on 11 cores, because 18 Workers ran at the same time. The absolute times are high for that reason. Compare the 2 columns, not the absolute numbers.
- For the RexWeb runs, the pane was started with `REX_SESSION` set by hand. Without it, the pane exits at once (see below).

## RexWeb fails in lineup today

Rex 0.1.0-preview.25 sets `REX_BLOCK` in each pane, but not `REX_SESSION`. Line 11 of `rexweb-pane` requires `REX_SESSION`. So the pane that `reviewSide` opens exits with this error:

```
rexweb-pane: line 11: REX_SESSION: rexweb-pane must run inside a Rex pane
```

`rexweb open` fails the same way, because it passes `-s` to `rex split` but does not put `REX_SESSION` in the pane's environment. GClunies/lineup#207 fixes this for lineup.

## Remote clients

RexWeb makes a floating `NSWindow` (`Sources/RexWeb.swift`, lines 471 to 482). It finds the Rex windows on this Mac with `CGWindowListCopyWindowInfo` (line 696) and puts the web view over the pane. The pane's own terminal shows only `rexweb · <url>`, from `rexweb-pane`. `rex capture` of the pane prints that line and nothing else. A Rex client on the phone or on another computer draws the terminal grid, so it can show only that line.

terminal-browser writes its frames as kitty graphics into the pane's terminal. `rex capture` of the pane prints nothing, because the pane has no text. Its frame transport is `auto` (`render.transport`), with the choices shared memory, file, and inline. A client that is not on this Mac can get only inline frames. The user has not yet looked at the pane on the phone or on a remote client.

## Agent control

RexWeb (`rexweb --help`): `open`, `ls`, `focus`, `close`, `nav`, `back`, `forward`, `reload`, `info`, `snapshot`, `click`, `type`, `press`, `eval`, `wait`, `screenshot`. Each command takes `-b <block>`.

- `snapshot` gave numbered refs, for example `[e36] link "Commits 8 (8)"`.
- `nav` to `/pull/206/files` worked. GitHub redirected it to `/changes`.
- `click` on a hidden pane failed: `Error: this pane isn't on screen, so it can't take clicks or typing.`

terminal-browser (`terminal-browser action [--browser <key>] -- <agent-browser command>`):

- `terminal-browser ls --all --json` gave the browser key, the Rex block ID of the pane, the CDP port, and the tabs.
- `action -- snapshot -i` gave refs, for example `link "Files changed (79)" [ref=e55]`.
- `action -- click @e55` on a hidden pane worked. `get url` then gave `https://github.com/GClunies/lineup/pull/206/files`.
- Each browser left its `agent-browser` process alive after its pane closed. After 4 of the 5 panes closed, 5 `agent-browser` processes still ran.

## Telemetry

RexWeb has no telemetry. Its source has no analytics code. Its only outside URLs are the Google search template and an `https://example.com` probe, which reads the default browser from macOS and sends no request.

terminal-browser sends PostHog events to `https://eu.i.posthog.com/i/v0/e/` (`browser/dist/main.js`, class `Telemetry`):

- `app_launched` once each day, `daily_active` once each day, and `app_upgraded` after an upgrade.
- `$exception` with the error type for a crash.
- Each event holds a random install ID, the version, the channel, the OS, the CPU type, and the terminal. GeoIP is off.
- Each sent event is also written to `~/.local/state/terminal-browser-*/logs/telemetry.jsonl`.

To turn it off, use one of these:

- Set `DO_NOT_TRACK=1` or `TERMINAL_BROWSER_NO_TELEMETRY=1` in the environment of the browser process. The values `1`, `true`, `yes`, and `on` work. This turns off the usage events and the crash reports.
- Run `terminal-browser config set telemetry.usage off` and `terminal-browser config set telemetry.crashReports off`.

On this Mac, `telemetry.jsonl` holds 2 events from 2026-11-05, from an earlier v0.15.3. The spike ran every command with `DO_NOT_TRACK=1`, and the file got no new events.

## Upstream acoyfellow/rexweb

The 2 upstream commits of 2026-11-22 add no behavior over GClunies/rexweb:

- `3f62eb0` "Guess a window only for the session Rex focused last (#1)" is the same fix as `9cadfa2` in the fork.
- `1869542` "Remove the code comment from #1" removes one comment.

`git diff 7fc0a47 upstream/main` shows only that comment and the fork's `scripts/sync-upstream`. The fork can install from acoyfellow/rexweb again.
