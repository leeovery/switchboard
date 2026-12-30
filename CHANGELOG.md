# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.10.0] - 2026-12-30

The dashboard now follows your terminal between light and dark, drawn in the theme you pick for each.

💥 Breaking
- The theme picker's `d` and `l` keys are gone — press `enter` to use a theme for dark or light, according to its own background, and `enter` again to fix it for both.
- The default theme on dark terminals is now `tokyo-night` instead of `nord` — pick `nord` with `t` to keep it.

✨ Added
- The dashboard and setup screen follow your terminal as it turns between light and dark, on terminals that report the change.
- Ten new built-in themes, for nineteen in all — Catppuccin Latte and Mocha, GitHub Dark and Light, GitLab Light, Gruvbox dark and light, Nord Light, Rosé Pine and Rosé Pine Dawn.
- The dashboard asks you to pick a theme when it starts with none chosen for your terminal's current light or dark mode.

🔧 Changed
- The theme picker is now a card that groups themes into dark and light over the undimmed page, and you can also move through it with `j`/`k`, a click or the mouse wheel.

🐛 Fixed
- Red text and bar colours stay readable on a highlighted row.
- A failed restart after an upgrade no longer risks leaving the dashboard frozen.

## [1.9.1] - 2026-12-30

Sessions are asked to ease sooner when a pool is being used too fast, but not once it has slowed by itself.

✨ Added
- `switchboard pace` now reports a pool's use over the last 20 minutes as `recent`, and says when a pool that was too fast is slowing.

🔧 Changed
- Sessions are asked to ease once a pool is more than 5% over what it can take (previously 10%), and only while its last 20 minutes are still too fast.
- Pool usage and capacity figures are now shown to hundredths of a percent.

## [1.9.0] - 2026-12-30

When a pool is used too fast, its biggest sessions are now asked to ease off first.

✨ Added
- Turn off pacing messages to sessions with `tell = false` under `[pace]`, or per pool with `tell_pace` — no restart needed, and `switchboard pace` shows when telling is off.

🔧 Changed
- Easing off now falls on the biggest long-running sessions first, by a quarter at most each time, while those using less aren't asked and `switchboard pace` shows why.
- The message asking a session to ease off now says where its use ranks among the long-running sessions.
- Claude is now guided to check that your computer has spare processor and memory before starting more work when the pool has room.

## [1.8.0] - 2026-12-30

Long-running sessions are now told when to ease off or when there's room for more, so the pool's week lasts without going to waste.

✨ Added
- Pace guidance for long-running Claude sessions — when the pool has been well over or under what it can sustain for half an hour, they're told what to aim for, at most once an hour.
- `switchboard pace` shows how fast the pool is being used against what it can take, and which sessions are using it, with `--session` for a subagent breakdown and `--since` for a longer span.
- The router now keeps switchboard's Claude Code hooks up to date as it starts — existing installs get the new pace hooks without rerunning setup, and hooks added this way stay out if you later remove them.
- The dashboard's Log and `switchboard events` show when a session was told its pool's pace.
- The JSON from `switchboard status` and `switchboard usage` now includes a `margin` field saying whether the pool will last the week ahead.

🔧 Changed
- `switchboard setup` and `uninstall` now rewrite only the hooks in Claude Code's settings file, leaving the formatting of everything else as it was.

## [1.7.0] - 2026-12-25

Claude can now get its guide to using switchboard from switchboard itself.

✨ Added
- `switchboard agent` prints the guide Claude follows to use switchboard — the installed Claude Code skill is now a single line telling Claude to run it first.

🐛 Fixed
- The dashboard's help now gives more typical examples of side requests — saying what a subagent is doing, checking an action in auto mode and searching the web.

## [1.6.0] - 2026-12-23

See where your tokens' worth goes, by who asked for them and by kind of token.

✨ Added
- Accounts' Tokens can be split by who asked — press `v` to see the share of the period's worth that went to subagents, conversations, side requests and compactions, with a row for requests that didn't say.
- A new line under the whole period's rows in Tokens shows what its worth went on: re-reading the cache, cache writes, output and new input.
- `switchboard history` gives both in its JSON for each week, and the skill switchboard installs tells Claude so, so you can ask a session what your subagents cost.

🔧 Changed
- The router uses less memory during long answers — it lets go of each request's body once it can't need to send it again.
- After this upgrade the router sums up each past day again, once, in the background. Older days take longer to open until it's done.

🐛 Fixed
- History no longer counts a session's move twice for an account that works in more than one pool.

## [1.5.2] - 2026-12-23

Usage limits now report more accurately when you can use your accounts again.

🐛 Fixed

- When every account in a pool is out, Claude Code is now told the soonest time any of them can take the request, rather than the last refusal's own reset.
- A limit naming several windows now lets each one go as it resets, instead of holding them all until the same time, in status, events, the Log and notifications.
- The router's refusal when only reserved quota is left now reads in Claude Code as the usage limit it is, with the time it lifts where known.
- Sessions on a model switchboard doesn't know are no longer moved to another account while idle, which could drop their earlier reasoning.
- A day too large to digest is now marked as such, so the router no longer reads the whole day again at each start.
- The usage check now tries Haiku 5.5 where Haiku 4.5 doesn't answer, and stops trying other models once the account itself is refused.
- Other limit headers the API sends are no longer mistaken for usage windows.

## [1.5.1] - 2026-12-22

History now judges how many accounts you need over more weeks of your use by default.

✨ Added
- History's JSON output lists which weeks its account verdicts were judged on.

🔧 Changed
- History's account verdicts now cover the last seven whole weeks unless you give `--since`, and its text output says how many weeks were judged and since when.
- Setup's summary names each primary account by its label rather than its ID.

🐛 Fixed
- `accounts token` no longer saves a pasted or piped token when the API doesn't answer for it, so a token cut short can't replace a working one — try again in a moment.
- History's account verdicts no longer count weeks up to the last one worked by an account you've since removed or moved to another pool.

## [1.5.0] - 2026-12-22

Support for Claude Opus 5.6 and Sonnet 5.6, and account moves after compaction for sessions whose reasoning is tied to their account.

✨ Added
- Claude Opus 5.6 and Sonnet 5.6 are now named and priced, and their sessions stay on their account while it has room, even after idling, to preserve their reasoning.

🔧 Changed
- Sessions on models whose reasoning is tied to an account can now move at the first request after a compaction, when little or none of that reasoning is left to lose.

🐛 Fixed
- Idle Claude Haiku 5.5 sessions are no longer moved to another account while their own has room, which lost their earlier reasoning.

## [1.4.1] - 2026-12-02

🔧 Changed
- The dashboard no longer redraws on every request-stream update while idle — it holds the screen still until the next redraw, cutting CPU use under heavy traffic.

🐛 Fixed
- Brightened numbers on the dashboard now highlight changes correctly when several stream updates arrive between redraws.

## [1.4.0] - 2026-12-02

✨ Added
- Dashboard goes calm after 10 minutes without input — it stops drawing motion and redraws about once a second, and any key, paste, mouse or resize wakes it; `--no-calm` keeps motion drawn for a dashboard left up on a screen.

🔧 Changed
- Sessions view with thousands of running sessions draws faster — only the call rows in view are drawn each frame.

## [1.3.7] - 2026-12-02

✨ Added

- Homebrew formula for macOS (Apple Silicon and Intel) — install with brew, then run `switchboard setup` to configure and `switchboard uninstall` to remove.

🔧 Changed

- The dashboard draws only the Switchboard rows on screen — with thousands of sessions running, each frame is much cheaper to render.
- Updating the Switchboard view as sessions change is faster with many sessions and accounts.

## [1.3.6] - 2026-11-24

🔧 Changed
- Pool margin wording is clearer when the pool will run out — it now reads "runs out ~Sat · lasts if you use 20% less" instead of "lasts at 20% less".

## [1.3.5] - 2026-11-24

See how near the pool is to running out, and how much busier use could get before it does.

✨ Added
- Pool margin on the Runway — after the pool's room it shows `lasts the week, 15% to spare`, or when it runs out and how much less use would last, with shorter forms on narrow screens.
- Status text now has a "Σ pool" section — shows the pool's room in the week, `pinned` where a pin holds, and the same margin.

🐛 Fixed
- Run-out forecasts now count an account whose token refusal lifts later in the week — it no longer counts as unavailable for the whole week.

## [1.3.4] - 2026-11-24

🔧 Changed
- Requests that ended early now show how they ended in the request card and the Log's status, as "200 broken off", "200 canceled" or "200 cut off" — the Log's stopped column falls back to this where the answer gave no reason.
- A request whose answer was cut off or broken off now counts as failed even with a 200 status, while a canceled request never counts as failed — this applies to the Log's failed mark, filter and count.
- Runway cards and lane words now cover a week that runs out or reaches its cap past the view's end, saying so at the lane's end as "out ~Thu 8 Oct" or "caps ~Thu 8 Oct".
- The Log help text now describes the failed mark and stopped column to match how requests are judged.

🐛 Fixed
- A lane that runs out before its week resets no longer reads as having room all week.
- Requests that ended while still streaming now show a broken-off answer as such, and no longer carry a stale broken-off state when retried.
- Event details no longer treat a request answered then broken off or cut off as unanswered by its account.

## [1.3.3] - 2026-11-24

🐛 Fixed
- A model's own usage window that its account hasn't used now shows as unused even when its account is held back by a limit or cap — previously it showed as limited or capped.

## [1.3.2] - 2026-11-23

Dashboard restarts itself onto an upgraded version, keeping what it showed.

✨ Added
- A dashboard left open across an upgrade waits for the router to move to the new version, then restarts itself onto it — keeping its preferences and the pool it showed.
- Compare notes how many accounts no longer here the all-accounts totals include.

🔧 Changed
- Past caps now use the reserve recorded with each reading, falling back to today's reserve only where none was recorded — changing a reserve no longer redraws the caps of past days.
- Weeks, capacity and limit verdicts judge each week's peak against the reserve it stood under at the time.
- Pool room in the router is judged by the reserve each reading recorded when replaying history, so it stays steady across restarts and reserve changes.

## [1.3.1] - 2026-11-23

✨ Added
- The readings history now records the reserve each account was held to, and a window reading shows it — summaries judge each stretch of a day by the cap in force at the time.
- The router records each account's windows again when its reserve changes, as by a config edit or a pin — so the history tells when the change took effect.

🔧 Changed
- A window that would offer room is now shown as held, and counts no room, allowance or reset, while its account's limit or cap lasts past its next reset — it can take nothing until the account is back.
- Which hold lifts last, a limit or a cap, is now judged more precisely when the times are unknown or equal, which sets the time an account is shown as back.

## [1.3.0] - 2026-11-23

✨ Added
- Support for Claude Fable 5.2 — it is now included in the Fable model family's usage tracking.

🔧 Changed
- Conversations on Claude Fable 5.2 are treated as bound to the account that produced their thinking, like Sonnet 5.5 — moving one to another account drops that reasoning.

## [1.2.0] - 2026-11-22

Dashboard heading shows the period as a clickable range and time readout.

🔧 Changed
- The period readout in the heading now shows its range between `-` and `+` and when it is between `<` and `>`, such as `- 30 days +  < to 1 Sep >` — a past week reads as a date span like `14–20 Sep`.
- Clicking `-` or `+` in the heading steps the period's length, as pressing the key does.
- The key line no longer shows the period keys, leaving them to help, and a phone's line keeps only `n` for returning to now while a past period shows.
- Compare's heading holds room for its widest state as `←→` steps along accounts, so the heading no longer shifts between one row and two.
- The period lengths listed in help and key descriptions are now named day, week, 30 days, 12 weeks and 12 months.

## [1.1.0] - 2026-11-22

Step back through past periods on the dashboard's Accounts, Projects and Sessions tabs to see what happened on an earlier day, week or month.

💥 Breaking
- `<` and `>` on the period dial now step back and on in time instead of changing the period's length — use `-` and `+` (or `=`) to change length.

✨ Added
- Step the period back and on in time with `<` and `>`, never before the ledger's first day or past now, and press `n` to return to now.
- Change the period's length with `-` and `+`, keeping its last day, so you can go from last week to the 30 days ending on its Sunday.
- Past periods are named by their day or dates (such as "yesterday", "last week" or "30 days to 1 Sep") in the heading and titles, drawn in a warning colour so they never read as now.
- Accounts in a past period show that period's own days, weeks, worth and limit facts, with weeks ending at the period's last week and limit days named by date.
- Detail's LATELY in a past period lists the router's events up to the end of the period's last day.
- Projects and Sessions in a past period list sessions that went on after it, and say which days' sessions are no longer kept.
- Worth for a past single day is charted by the hour.
- Start times in a past period show their date and, for another year, their year.

🔧 Changed
- A past period hides what only tells now: account states, token lines, USAGE, WEEK USED, SESSIONS and routing marks, and Projects' live column.
- The Sessions list's period line fits its sessions, requests and worth into the width more gracefully.
- Choosing the last session with ↑ or ↓ in Sessions' List or a project's SESSIONS now scrolls to show the words after it too.
- Tokens' total row names the period in full where it fits, otherwise by a short name.

🐛 Fixed
- The day-rule above ended sessions no longer shows without a session under it.

## [1.0.6] - 2026-11-20

✨ Added

- Click the pool's label in the dashboard title row to switch to the next pool, same as pressing P.

## [1.0.5] - 2026-11-19

🐛 Fixed

- After a restart, past usage readings are credited to the pool each account was in when it was read, so moving an account between pools no longer skews pool demand, room and rate history.

## [1.0.4] - 2026-11-19

🔧 Changed

- The dashboard title shows the pool name as a padded label in the badge's style, tinted with a colour unique to each pool — pools are easy to tell apart at a glance.
- The title row spacing is tighter between the badge and pool label, and phone tabs now sit a blank row below the badge.

## [1.0.3] - 2026-11-19

✨ Added
- COMING UP and LATELY show a two-line short form on the Overview when space is left over — they no longer stay folded to a single heading line while rows sit blank.

🔧 Changed
- Per-account usage bars on the accounts detail view now stretch to fill the row — the percentage and words sit at the row's end.
- The session column in the project sessions list and the sessions list sizes to its widest name — the other columns end at the frame's edge instead of leaving a gap.

## [1.0.2] - 2026-11-19

💥 Breaking
- The `w` key and the saved "show models' windows" preference are gone from the dashboard — a model's own week (e.g. Fable) now shows automatically wherever an account has used it.

✨ Added
- Sessions are named after the tmux or zmx terminal session they were started in — shown in the Sessions list, project pages and session page, and searchable in the Log's find.
- Sessions started with `claude --worktree` are placed in the worktree's folder, and worktree names show on Sessions and Projects, with an optional Nerd Font tree marker via `[dashboard] nerd_font = true`.
- Accounts held because their usage read was refused (subscription lapsed or token refused) now appear as "held" events in the Log, LATELY and notifications, with the sessions they moved and when the hold lifted.
- Runway marks the stretch before a newly added account's first reading with dots and "new since …" words, instead of leaving it blank.
- `switchboard pool` JSON now lists each pool's resolved absolute `paths` beside `dirs`.
- Setup offers to add its shell line for completions alone when your shell already runs switchboard's claude but hasn't loaded its completions.
- Setup's new pool card warns of directories that aren't on this Mac, as `pool add` does.
- Held windows read "cap · back Mon" or "limit · back Sun" in narrow spaces, instead of just the time.
- Ended sessions' summaries now remember the pool each idle account was in, so pool histories show idle accounts correctly.

🔧 Changed
- Sessions' List shows each session by project and name, with ids added only to tell apart sessions that would otherwise look alike.
- `history --windows --json` now includes the pool and its label.
- `usage` model-window flags (e.g. `--fable`) work only where some account has used that window, with clearer errors.
- Restarts the router's binary refuses to start are now called "put off" instead of "held".
- Runway's COMING UP and LATELY now take the full frame width when stacked.

🐛 Fixed
- Pool labels made of invisible characters or spaces now fall back to the pool's id instead of showing blank.
- Labels split by invisible characters can no longer smuggle in a token-like string.
- Events printed by `switchboard events` now pair each hold with its lift, as the Log does.
- Moves counted for all accounts now add up the same in the Log, dashboard and history.
- The pool's totals on ROUTING now match the sum of its accounts' sessions and requests.
- Concurrent writers (ledger, tokens, preferences, logs) now share one file-locking implementation, making lock handling more consistent.
- A month's "reached cap" mark on Accounts' reach chart now shows when any of its weeks hit the cap.

## [1.0.1] - 2026-11-18

🐛 Fixed

- Token creation is recognised again with newer Claude Code versions, which dropped " successfully!" from the confirmation line.

## [1.0.0] - 2026-11-17

Restore your config, accounts and history onto a new Mac with `switchboard import`.

✨ Added
- `switchboard import` on a Mac with no config lays down the config from an exported folder — setup then only asks for each account's token, and pools keep the ids the history names.
- Export now copies the config, with comments and secrets left out, into the Mac's folder — it is skipped, with a warning, where the config holds a token or credentials.
- Import maps each exported pool onto the pool here holding its accounts, and says which pools it kept apart and how to read them with `--pool`.
- `history --json` and `sessions --json` now report the pool they are of, and `sessions --json` says whether sessions came from the router or the ledger.
- `pool add` and `pool edit` warn about fence directories that don't exist on this Mac.
- `pool add` and `pool edit` say what the change means for sessions started outside every fence and for which pool the verbs act on without `--pool`.
- Pricing for Claude Fable 5.2 added, with prices re-checked as of 17 November.

🔧 Changed
- `claude` now starts on an account the router routes and doesn't hold back, passing over one that is held back or not yet routed — the same applies with the router down, using its saved state.
- An account whose last usage read was refused (subscription ended or token refused) is held back from requests, and requests report it as "read refused".
- Pool directories added or edited by verb are written from `~/` where inside your home, so a config travels between Macs.
- Folder matching for pool fences ignores differences in how accents are written, as macOS does.
- Pasting a token that belongs to another configured account now names that account and the command to give it the token.
- A missing config now points you to `switchboard setup` instead of printing an example config.
- Removing an account says what happens to its pool's primary, or that the pool has no accounts left, and notes that sessions may have started on another account's token.
- `pool add` before the router has made pools gives clearer steps to start the router and retry.
- Giving a pool's label to a pool command says to use its id.
- The dashboard's project SESSIONS page shows how many sessions are out of view.
- Dashboard key-line arrows can be clicked.
- `status --session` no longer fills the log with a repeated warning when the config can't be loaded.

🐛 Fixed
- Lines appended to a day's history file by one router while another is draining are no longer lost during rewrites or compression.
- History rounds are held while the move onto account ids runs, so a day is no longer summarised half-renamed.
- Upstream addresses with credentials, queries or fragments are hidden in error messages and logs.
- The year view's BY MONTH marks the first of the 12 months as starting part-way through it where it does.
- A day asked for in history is priced as one day, not as a whole week or month, where periods begin on the same day.
- `history --json` no longer drops the files' lines and bytes except for a pool of several, and leaves out summary internals.

## [0.9.3] - 2026-11-17

🔧 Changed
- Session page scrolls faster on sessions with thousands of turns — turns are laid out only as they come into view
- Story graph on the session page draws faster on long sessions — its columns no longer cost every request sent

🐛 Fixed
- On macOS, keys typed or wheel turns a busy dashboard or setup screen fell behind on are no longer left for the shell to read after quitting

## [0.9.2] - 2026-11-17

🔧 Changed
- Scrolling over the Projects list now follows your Mac's scroll direction setting — the chosen project moves the way your fingers move, whether natural or traditional scrolling is on.
- The Projects page holds a steadier layout as you move between projects — the list, WORTH BY chart and sections no longer jump as the choice changes.
- When rows run short on Projects, WORTH BY's chart squeezes first, then the list shrinks, before ON ACCOUNTS, BY MODEL and WORTH BY leave.

## [0.9.1] - 2026-11-16

✨ Added
- Sessions a claude starts within another session now stay in that session's pool, and outside any repository run in that session's project — so a claude started from a script in a scratchpad counts as the session's work (macOS only).
- Projects groups sessions started in a Claude Code scratchpad under the project the scratchpad is for, and shows sessions from other temporary folders as one "temporary folders" row.
- Mouse wheel over the Projects list chooses a project at a time.
- Accounts that left a pool keep their past work in that pool's history, requests, events and sessions, named by label with where they are now ("now in Acme").
- Accounts whose subscription has ended show as "lapsed" (and refused tokens as "refused") in status, the dashboard and Runway, and are held back from new requests until a read comes back clean.
- Config ids written by switchboard now carry a "do not edit" note.

🔧 Changed
- The dashboard's refresh after a window resets leaves accounts with a refused read to their backoff; `R` and `--refresh` still probe them at once.
- Dashboard headings are drawn in a brighter text colour than labels.
- Dashboard drawing is faster, with large usage blocks measured without being drawn.
- Chart columns on worth charts spread evenly across the available width.

🐛 Fixed
- Long working directories and projects up to 1024 bytes are now kept whole in the ledger instead of being cut or dropped at 200.
- Graphs cards show why an account's reading is stale (subscription lapsed, token refused, or when it was last read).

## [0.9.0] - 2026-11-15

Dashboard reorganised around projects, a shared period dial and a Trends tab, so you can see where your use went over any period.

## ✨ Added

- Projects tab — ranks every project (repository) with sessions in the period by worth at API prices, with live sessions, requests, a per-model-family bar, and a page for the chosen project showing WORTH BY, BY MODEL, ON ACCOUNTS and its sessions.
- One period dial shared by Accounts, Projects and Sessions' List — `<` and `>` step today, this week, 30 days, 12 weeks and 12 months, and the choice is kept for next time.
- 12 months period — the new longest period on the dial.
- Sessions' List covers the whole period — sessions are grouped under a rule for the day they ended, with started times and a period total at the foot.
- Accounts' Tokens view — ccusage-style tokens split by account, model or both, now over the dial's period with a total row, cycled with `v`.
- WEEKS and WORTH charts on Compare — each account's weekly peaks and its worth over the period in finest-fit buckets, with cap markers and limit counts.
- Detail's weeks section — shows as many weeks as fit (at least the period's own), with WORTH, and with all accounts shown as bands or a table.
- Sessions now record the project they ran in — `switchboard run` finds the repository (including worktrees) and tells the router.
- Trends' YEAR, BY MONTH and MODELS BY DAY sections — toggled with `y`, `m` and `d`; `v` and ←→ choose what YEAR shows.

## 🔧 Changed

- Graphs is now Trends — an existing History or Graphs tab choice opens Trends with YEAR shown.
- Detail's LATELY lists every router event for the account, filling the view, and the list divider runs the full height.
- Key line drops optional key groups first when it doesn't fit, before falling back to the phone layout.
- Weeks' verdict wording is replaced by limit-hit and left-at-reset facts — "limit hit 3 of the last 7 weeks · 9% left at a reset".
- Pool switching with `P` keeps the tab and the period shown.

## 🗑️ Removed

- History tab — its Year, BY MONTH and Days moved to Trends, Tokens to Accounts, and its Weeks verdicts and BY ACCOUNT strips are gone.

## 🐛 Fixed

- Detail's SESSIONS stay in view as the focus moves, the period steps or a page above them changes size.

## [0.8.1] - 2026-11-15

🐛 Fixed

- Runway tab no longer leaves a blank row between its heading and the first axis row, so its lanes sit correctly under the heading.

## [0.8.0] - 2026-11-15

Choose which Claude accounts work on which projects, by fencing pools of accounts to directories.

💥 Breaking
- Sessions started inside a fenced pool's directories now use that pool's accounts alone, and refuse to start rather than fall back to Claude's own login or another pool's account — fence only what you mean to, and add an account to a pool with `switchboard accounts add --pool`.

✨ Added
- Pools of accounts fenced to project directories, which apply to every folder beneath and to git worktrees of repositories inside them, so a session only ever uses its own pool's accounts.
- `switchboard pool` lists pools, and `pool add`, `pool edit` and `pool remove` make, fence, relabel and remove them.
- `--pool` on `accounts add` and `accounts edit` puts an account in a pool or moves it between pools, with a new-pool option on setup's add and edit cards.
- `--pool` on `status`, `usage`, `history`, `requests`, `sessions`, `events`, `pin` and `dashboard` reads or acts on one pool; the pool defaults to the only one, else the unfenced one.
- Each pool has its own primary, pin, sessions, history and priming schedule, and its work never shows on another pool's screens.
- Press `P` on the dashboard to turn to the next pool; the title row names the pool shown, and a pool with no accounts says so with how to add one.
- Pool labels now appear in `accounts` output, JSON output, notifications and event text once there is a second pool.
- On first start, the router moves your history and accounts into a single `Default` pool, once, by itself.
- Setup's sign-in addresses open in a private window for every account but the first pool's primary.

🔧 Changed
- The browser and Claude apps are signed in to the first pool's primary alone; other pools' primaries serve only their own sessions.
- Setup's add card now asks you to choose a plan rather than defaulting to none.
- Runway lanes draw an account at its limit with a heavier mark.

🐛 Fixed
- The dashboard releases screens it has left behind instead of holding them in memory.

## [0.7.2] - 2026-11-13

🔧 Changed
- Sessions list routing now reads briefly — "from work · at its cap", "pinned", or "new session" instead of the full routing sentence.
- Sessions list model and worth columns stay whole and no longer get cut as the list scrolls or narrows.

🐛 Fixed
- Account names in the Log's routing and event text, request cards and the Overview's running sessions now show as the dashboard names them, cut to fit, instead of raw account ids.
- Account marks (◆, ▲) now line up and end a cell before the next column in the Usage, History, Routing and Overview tables, wherever names start.
- The pool's name in the Graphs glance now shows as the pool rather than as a row name.

## [0.7.1] - 2026-11-13

Runway and Graphs now chart the week only, and Runway gains a LATELY history of what befell your accounts.

💥 Breaking
- Runway's 5-hour view and the `<`/`>` window keys are gone, and Graphs' 5-HOUR section and its `f` key are gone — use the week view; a kept 5-hour setting is ignored.

✨ Added
- LATELY on Runway — shows caps, limits, refused tokens, pressure and room-again events from the past week, beside or under COMING UP where there is room.
- Sessions are named by their directory in LATELY and event details, and session lists show the directory beside the id in SESSIONS and Accounts' Detail.
- Events from the router now carry the session's directory, so pins and moves keep their names.

🔧 Changed
- Graphs' WEEK cards sit at most two across and at equal width, so the same burn draws the same slope on every card.
- GLANCE and WHEN YOU WORK grow with the terminal width and share spare space, with square hour cells in WHEN YOU WORK.
- `switchboard status --session` prints the account's label rather than its id; `--json` still uses ids.
- Account names and marks line up in one column across the Overview's USAGE, ROUTING and SESSIONS.
- With Runway's account column collapsed, lanes start at the left edge and each use sits under its lane's start.
- Times a week back in LATELY and pressure notes show their date, such as "5 Nov 15:00", instead of a weekday that reads as today.
- A kept section list naming only unknown or retired sections now opens on the default sections.

🐛 Fixed
- Runway's "now" label no longer gets cut off when now's column is the first.

## [0.7.0] - 2026-11-11

Accounts are now identified by ids switchboard makes from each subscription, with a label every screen shows.

💥 Breaking
- `switchboard accounts add` now takes the account's label, not an id (`accounts add <label>`), and `--label` is gone — give the label as the argument; the id is made from the token's subscription.
- Commands that take an account (`pin`, `run --account`, `requests --account`, `accounts edit`, `accounts token`, `accounts remove`) take its id, not its label, and refuse a label — use the id shown by `switchboard accounts`.
- Every account must have its own label, unique ignoring case, so `accounts edit --label ""` (which showed the account by its id) is no longer allowed.
- Routing-card number keys (0–9) no longer pick accounts — move with ↑↓ and pick with space.
- Exports now carry a newer folder version, so a switchboard from before account ids refuses to import a folder exported by this one — upgrade that Mac.

✨ Added
- Accounts get ids made from their subscription's organization, so the same subscription keeps the same id on every Mac, and a removed account re-added with a token from its subscription returns under its old id with its history.
- Existing accounts and their history move onto the new ids once, by themselves, when the router first starts — history commands and the dashboard wait until it's done and say what holds it up.
- When a token doesn't settle which account it is, `accounts add` and setup ask whether it's new or one this Mac had (`--new` or `--returning <id>` answer it).
- A token for a different subscription than its account's is detected: the account takes no requests, shows "wrong token" and the fix, and a notification event is recorded.
- Removed accounts keep the label they last showed and appear under it in history, requests, sessions, events and the Days page.
- Exports and imports carry an accounts record, joining accounts across Macs.
- Export history now includes the accounts record.
- Damaged compressed day files are repaired automatically, keeping the lines before the damage and setting the original aside.

🔧 Changed
- Dashboard screens, setup tables and cards name accounts by label, with the numbering column removed.
- Setup's add-account card asks for a label and plan only; the id is no longer typed.
- Adding an account no longer keeps an existing token file; it takes a token and checks it first, and nothing is saved if the API doesn't answer.
- `switchboard accounts token` refuses a token from another subscription and points to adding it as its own account.
- A request that no sendable account can take now gets a 503 instead of going out on an unusable token.
- Setup shows every unsaved token on exit, each labelled with its account.
- Import tells you which folders it passed over and why, and fails if none can be taken in.
- `pin` errors list accounts by id and label.

🐛 Fixed
- Config edits that collide with a concurrent change report a clear "changed while being edited" error.

## [0.6.0] - 2026-11-11

💥 Breaking
- The pin in status JSON no longer carries the single `account` field — read `accounts` instead.

✨ Added
- Every JSON object printed by the data commands, including `events` and `requests`, now carries `"schema": 1` as its first field.
- Requests whose answer the upstream cut off part-way are marked "broken off" in `requests`, the request stream and the ledger.
- Adding or replacing an account's token is refused when its subscription already belongs to another account — it names that account and nothing is saved.

🔧 Changed
- History's weeks and verdicts treat an account as at its limit when its peak reaches its cap (100% less its reserve), and show "at its cap" in the legend.
- Answers the upstream breaks off part-way now count as failures in the router's health.
- Plan sizes for the forecast and History's replay use one shared table, and an account with an unknown plan takes the most common size among the accounts instead of every account counting as 1.
- Summarising the request ledger under a new version now happens in small parts between writes, so the router no longer stalls on it.
- Token probes go upstream over the router's own connections, which are renewed after the Mac wakes.

🐛 Fixed
- Dashboard preferences changed in quick succession or from several dashboards no longer overwrite one another, and changes made just before quitting are kept.
- The dashboard no longer re-asks for the request stream every second when the router keeps ending it, backing off instead.
- `uninstall` now finds switchboard's startup line where your login shell says it reads its startup file, and says so when it couldn't ask.
- Interrupting `uninstall` while it asks the login shell now stops it with a note on how to finish.
- Importing history no longer drops an event line that changed back to an earlier state.
- A day's readings compressed while new lines were still arriving no longer lose the later lines.

## [0.5.6] - 2026-11-10

🔧 Changed

- Runway's wording under each lane is shorter — stretches read `capped 14:31`, `out 13:58`, `out ~16:05` or `caps ~15:45` instead of "at its cap", "runs out … at its pace" and similar.
- Runway's lane words that don't fit where a stretch starts now shift left to fit instead of being cut, and only drop trailing parts when even that isn't enough.
- A cap or run-out that ends as the view's window resets now says `resets 17:10` in place of `back 17:10`, rather than adding "as its 5-hour resets" after it.
- Account cards on the graphs view carry the same shorter Runway wording, without a separate "at its pace" tail.

## [0.5.5] - 2026-11-09

✨ Added

- Runway notes when run-outs are still being learned — a line under the heading says forecasts firm up once switchboard has a day of your sessions.
- Usage printouts list a note under each account whose token's year is nearly up or already up.
- Run-out times a week or more ahead on the same weekday now show a date, such as "~Thu 12 Nov", instead of a bare weekday that read as today.

🔧 Changed

- `switchboard run` still routes through the running router when the config can't be read — it uses the accounts the router names and says so, instead of starting Claude Code without switchboard.
- Forecasts in the first day assume sessions stay on their account, so they lean toward an early run-out rather than room that isn't there.
- Dashboard rows to spare are shared out more steadily as the window grows, so sections no longer switch off to a shorter form when it gets taller.
- Prices in the config must now be between 0 and 1,000,000 — larger values are rejected as wrong.

🐛 Fixed

- Costs and plan comparisons too large to hold no longer wrap round to wrong figures — they read as unpriced (`too_large`) instead.
- Run-out and "back" times a week ahead no longer read as today in short usage cells.
- Readings history now warns when it couldn't read some lines.

## [0.5.4] - 2026-11-09

🐛 Fixed

- Status "on pace for" projections no longer round up to the window's limit when still short of it — a figure like 99.6% now reads "99%" instead of "100%".

## [0.5.3] - 2026-11-09

Week run-out forecasts now come from a simulation of how the router will spread the pool's use, instead of a straight-line pace.

✨ Added
- `switchboard uninstall` — takes away what setup put on your Mac (service, shell startup line and files, Claude Code session hook, skill, claude link), keeping config, tokens and history unless you add `--all`.
- Weekly run-out forecasts that account for how the router would spread new sessions across your accounts and how long sessions stay on their account.
- The router remembers how long sessions stay on an account across restarts.

🔧 Changed
- A week's run-out time further than a day ahead now shows as the weekday alone, such as `out ~Tue`, instead of a clock time — the dashboard and `status` both show it this way.
- Heading lines, keys and help in the dashboard now describe a week's heading as forecast rather than at its recent rate.
- `service status` now says that a LaunchAgent that was loaded before the router's copy will run the copy from the next login, and that `service install` has it run now.
- Setting or clearing the global pin now takes effect at once in the router's picture of the pool's room.

## [0.5.2] - 2026-11-06

✨ Added
- Three new built-in dashboard themes — GitLab Dark Grey, Horizon and Nord Wave, bringing the built-in set to nine.

## [0.5.1] - 2026-11-06

Desktop notifications on macOS now post through a dedicated Switchboard app with its own name and icon.

✨ Added
- Notifications post from their own Switchboard app on macOS — it asks for permission once as the router starts, and falls back to osascript if the app can't be set up.
- A warning in the log when macOS blocks Switchboard's notifications, pointing to System Settings → Notifications → Switchboard.

🔧 Changed
- Notifications still posting when the router stops are cut off after a short deadline (3 seconds by default) — a hung post can no longer hold up shutdown.
- Failed notification posts now log the last line of the error the program gave, with token-like text hidden.

🗑️ Removed
- `switchboard service uninstall` now also removes the notifications' app and unregisters it from macOS, reporting any part it can't remove.

## [0.5.0] - 2026-11-05

Two bodies of work here: the router's own copy of switchboard that keeps macOS permissions through upgrades, and scheduled history export. They're roughly co-equal, so the headline names both.

The router keeps macOS permissions through upgrades and can export history to a folder on a schedule.

✨ Added
- Scheduled history export — set `[export] dir` in the config (an absolute path or one starting `~/`) and the router exports the history there at start and hourly, with no restart needed to change the folder.
- Export state in the router's status — shows the folder, when it last succeeded, when a running export began, and why the last one failed, with plain guidance for macOS permission refusals and locked files.
- `switchboard service status` reports when the router's copy is missing or not being run by launchd, and says to run `switchboard service install`.

🔧 Changed
- The LaunchAgent now runs the router's own copy of switchboard at a fixed path — what macOS allows the router holds through upgrades, and upgrades are copied over it at restart.
- A router started from a service installed before the copy existed moves over to the copy as it starts, and puts the plist back if the move fails.
- `switchboard service uninstall` also removes the router's copy.
- Restarts wait for a running export to end, and `service restart` is refused meanwhile, as is shown in the restart-due status.
- `switchboard service restart` during setup says the router is up and not restarted when an export is under way.
- Exports clean up files that interrupted writes left behind, and warn once about any that can't be removed.
- An export into a folder on an unmounted disk fails rather than creating the folder on the Mac's own disk.

## [0.4.1] - 2026-11-04

Back up and merge your history across Macs with the new `export` and `import` commands.

✨ Added
- `switchboard export <dir>` copies this Mac's request ledger, summaries, readings history and router events into its own `mac-<id>` folder — keep it in Dropbox or iCloud Drive and the history outlasts the Mac.
- `switchboard import <dir>` brings in the history from each Mac's exported folder through the running router — repeated imports add nothing, and days past your keep settings are left out.

## [0.4.0] - 2026-11-03

Support for Ultra accounts that have no 5-hour limit, with plans renamed to Pro, Max and Ultra.

✨ Added
- Accounts with no 5-hour window (verified Ultra) are handled throughout — the dashboard, `usage` output and routing card say "no 5-hour limit" instead of showing an empty bar.
- The pool, Runway and Graphs leave out the 5-hour window when fewer than two accounts have one, and `< >` disappears when only the week is offered.
- Setup skips the Priming step when every account is on Ultra, since there is no 5-hour window to start.
- The router notices when an account stops or resumes reporting its 5-hour window, and stops priming it.

🔧 Changed
- Plans are now named `pro`, `max` and `ultra` in config, commands and views — the old names `max5x` and `max20x` still load and are accepted.
- `accounts edit` reports when it rewrites an old plan name to its new one.
- The add card now says "Pro, Max or Ultra plan".

🐛 Fixed
- The usage block no longer picks the wrong layout for a single window, where big bars could be skipped even though they fit.

## [0.3.0] - 2026-11-02

Setup is now a full-screen walkthrough that creates each account's token for you.

💥 Breaking
- `switchboard setup` now needs a terminal for both input and output — the old line-by-line prompts are gone; without a terminal it prints the commands that do each step alone.
- `switchboard accounts token <id>` now makes the token itself with `claude setup-token` when run at a terminal — add `--paste` to type or paste a token as before.

✨ Added
- Full-screen setup, a page per step (Accounts, Priming, Service, claude link, Skill, Done) — add, edit and remove accounts, make the primary, set priming, and press `enter` at the end to open the dashboard.
- Setup creates each account's token for you: it runs `claude setup-token`, opens the sign-in page in your browser (the primary's) or a private window (other accounts), checks the token and saves it, with `p` to paste one instead.
- Duplicate-subscription check — a new token that belongs to another account's subscription is refused.
- `switchboard accounts edit <id>` with `--label`, `--plan`, `--primary` and `--reserve` — change an account without editing the config by hand.
- Token expiry tracking — each token's year is shown on the Accounts page, in the dashboard and in setup, and desktop notifications warn at 30 and 7 days before it ends and when it has expired.
- Setup offers to add one line to your shell's startup file so `claude` goes through switchboard, and writes switchboard's own shell files with PATH and completions for zsh, bash and fish.
- Session hook — a Claude Code session that didn't start through switchboard now says so.
- Setup asks your login shell which `claude` it actually runs, and explains what to fix if it isn't switchboard's.
- Setup warns when the router and setup look at different state, config or Claude Code directories.

🔧 Changed
- `switchboard service install` keeps the flags and environment variables of the plist already in place, and reinstalls when the plist differs from the one this version writes.
- `switchboard service status` shows whether launchd is running the router and its pid, and says when the answering router is not the one the plist runs.
- Installing the service now finishes the swap once begun, even on an interrupt, so the router isn't left down.
- Removing an account says clearly when its token file couldn't be deleted, or was a link whose target is kept.
- Restarts and status checks look for the router where the installed plist keeps its state.

🐛 Fixed
- Token files that are symlinks with relative `..` targets are now followed correctly when writing.
- Concurrent log-directory locks no longer fail when interrupted by a signal.
- The router now returns an error instead of an empty 200 when it can't encode a JSON answer.

## [0.2.10] - 2026-10-27

🐛 Fixed

- Restarting or stopping the service on macOS 26 now waits until launchd has fully let it go — avoids "Input/output error" failures when loading it again right after.

## [0.2.9] - 2026-10-27

💥 Breaking
- `claude` now starts nothing when the router isn't running or can't be routed through, instead of connecting directly — set `when_router_down = "direct"` in the config, or `SWITCHBOARD_WHEN_ROUTER_DOWN=direct claude` for one launch, to keep the old behaviour.

✨ Added
- `when_router_down` config setting (`stop` or `direct`) and a per-launch `SWITCHBOARD_WHEN_ROUTER_DOWN` override — `claude` says why it didn't start and how to go on.
- The router asks its new binary whether it could start before restarting into it, and holds the restart if it refuses — `service restart`, `service install`, `status` and the dashboard say why, so a newer version rejecting your config no longer takes the router down.
- `status` shows the router's document while it still answers when the config can't be read, then reports the config error.

🔧 Changed
- `claude` waits up to 5 seconds for a slow router and keeps asking for the first 2 seconds if it isn't running, as it may be restarting — it used to give up after half a second.
- A router that answers but reports unhealthy is routed through anyway, with a warning, instead of falling back to a direct connection.
- A `claude` started inside a routed session restores your own environment, and falls back to that session's router when switchboard can't take part.
- `claude --version` and `--help` go straight to Claude Code without touching the router.
- The router reads idle accounts itself every 5 minutes (was 30), and the dashboard no longer has it probe on an interval — R still reads them at once.
- Accounts whose probes keep failing back off up to 30 minutes, and the router remembers that across restarts.
- Only the newest three corrupt state or preferences files set aside are kept.
- The launchd log is trimmed when the router starts, and the service runs as an interactive job so launchd doesn't throttle it.
- Stopping the router answers the health checks it has already accepted, so a launcher doesn't mistake it for gone.

🐛 Fixed
- Accounts keep the same number on every dashboard tab and in the routing picker while the config and the router disagree, such as after removing an account before a restart.
- A pin or unpin that the router closed on without answering now says it may or may not have taken effect, instead of reporting the router as not running.
- A window the router can never read no longer logs a warning at every probe.

## [0.2.8] - 2026-10-26

A new Graphs tab shows every account's burn-down at a glance, in place of the Overview's GRAPHS section.

💥 Breaking
- The Overview's GRAPHS section and its `g` and `v` keys are gone, as is the account focus on ↑↓ — use the new Graphs tab; ↑↓ now scroll USAGE.

✨ Added
- Graphs tab with a burn-down card per account for the week and the 5-hour window — shows room left, where each window is heading and where it runs out, with a Σ pool line and legend underneath.
- POOL section stacks each account's room across the week, showing the pool's total and where it is heading.
- GLANCE section gives every account and the pool a sparkline per window, with room left and usage's words.
- WHEN YOU WORK section shades requests by hour and weekday over the last four weeks — the ledger now records hours for each day from here on.
- Graphs sections toggle with `w`, `f`, `o`, `g` and `h`, are kept for next time, and hide on a click of their heading.
- Tabs on a phone-width terminal now wrap over as many rows as they need.

🔧 Changed
- Days' key now scrolls with the strips when the view is too short to hold it.
- Tokens' view drops the blank row under its heads when space is short.
- Sessions' List drops its ended rule and trims the today line when space is short.
- The title row drops the clock's date, then its time, when the row is too narrow.
- ROUTING now sits beside USAGE's blocks by account on wide terminals, whether or not other sections show.
- Old saved preferences for the Overview's GRAPHS section are dropped on the next write.

🐛 Fixed
- The ledger no longer re-summarises a day under a new summary version before its first round has written it.

## [0.2.7] - 2026-10-24

✨ Added
- Fluid dashboard layout — every tab now adapts to any terminal width and height instead of switching to a fixed "phone" layout below set breakpoints.
- Accounts' Compare turns into a row-per-account view when the columns won't fit, and Detail stacks its parts when the wide form won't fit.
- Overview SESSIONS lists the busiest accounts first, keeps its row order steady between refreshes, and shows as many sessions as fit with a "+N more" row.
- Runway's COMING UP flows into two columns where there's room, and says how many lines are out of view when it can't show them all.
- Runway's pool lane now draws a distinct ▂ mark where the pool is at its limit.
- Page up and page down on scrolling views now move by exactly a page without skipping or repeating rows.
- Session turns' open requests now size to the rows available and stay in view on resize.

🔧 Changed
- USAGE scrolls a row at a time, with each window's heading kept at the top while its rows scroll.
- USAGE's blank rows, then its key line, give way as rows run short, before sections fold.
- Account names are cut consistently at 24 cells with an ellipsis, and wide columns narrow only as far as the names need.
- Headings now keep their state text from moving between one row and two as loading or periods change.
- Accounts' Detail shows as many weeks as fit, wraps THIS WEEK's figures across rows, and the heading rule counts the weeks shown.
- History's Weeks, Days, Tokens and Year lay their columns out by available width, dropping columns in a fixed order, and the Year's numbers move beside or under the grid as space allows.
- Routing and the Log's panel cards widen to fit long account names, and the Log's Requests and Events columns give way in a set order.
- LATELY lines use their short form per line only when the full form doesn't fit.
- Switchboard lanes adapt their spacing to the rows available, keeping the key when it fits.
- Large ratios now read as whole numbers from 100×, such as "123×".
- Router startup probing now skips accounts that can't be probed yet.

🐛 Fixed
- Long turn lengths, request counts and worths now stay readable instead of overflowing, such as "16h…" and "99,999+".

🔒 Security
- Account labels are now limited to 100 characters.

## [0.2.6] - 2026-10-20

✨ Added
- Finished days are now digested into small per-day files (session states, a day head, and rows) — the router builds them in the background so the dashboard no longer replays whole days of raw requests.
- Session pages open fast by resting on a stored session state instead of re-reading every line, and a turn's older days read from stored rows.
- The Log's find reads each past day's sessions from its stored day head when one is available.

🔧 Changed
- The Log reads past days back through its active filter, skipping days and chunks that can't hold a match, and re-reads days when the filter widens.
- Session pages and Log rows are built from compact stored records, and request costs are summed as token counts and priced when shown.
- Runway's COMING UP no longer numbers accounts in the collapsed view; the name alone is shown.
- Reading a session's recent lines reads each day back from its end, stopping early once it passes the span asked for.

🐛 Fixed
- Request lines given twice by the ledger's files are now counted once consistently across session pages, turns and the Log.
- The Log's new-line count no longer counts rows from days read back again after a filter change.
- Closing the Log's find now drops its day summaries, so a late read no longer lands after it closes.

## [0.2.5] - 2026-10-18

✨ Added
- A busy session now moves to a different account at its compaction — when that account's week would otherwise reset with room unused, the session switches there since little cache is left to lose.
- The routing reason for such a move reads "compacted: side would reset with 35% of its week left".
- Debug logging explains why a session stayed on its account after a compaction.

🔧 Changed
- Only the main conversation's compaction triggers a move — a subagent's compaction is ignored, so the session's cache is kept.

## [0.2.4] - 2026-10-18

✨ Added
- `w` shows and hides each model's own window, such as Fable's week, on the Overview, Accounts' Detail, Sessions and a session's page — hidden at first and remembered; a model window nearing or at its limit shows either way.
- `a` on Runway collapses the account column to each account's number, marks and use, giving the chart more room; COMING UP then numbers its accounts. Remembered.

🔧 Changed
- Windows are listed the week first, then the 5-hour, then each model's own — on the Overview, in `usage`, GRAPHS, Sessions, the routing card, a session's page, Accounts, `status`, `history --windows` and the Log's cards. The JSON keeps its order.
- Runway opens on the week.
- Σ pool's percentage is its accounts' mean use, so a reserve no longer reads as use; its words still count the room to their caps. `status --json`'s `pool.windows[].used` is the mean, left out where no account's use counts.
- USAGE's blocks are a blank row apart, two only where GRAPHS' charts sit beside them.
- Runway's pool lane is named `Σ pool` on its top row, without the rule above it or the step-by-step words.
- The heading's clock keeps time, bright, while a card is open, so a card left open doesn't read as a hang.
- A phone's view tabs have a cell either side, and a session's path is drawn brighter.

🐛 Fixed
- An account without a usable token adds no room to the pool, as its row shows none.

## [0.2.3] - 2026-10-17

🐛 Fixed
- The dashboard holds far less memory for today's request lines — the ledger follower now keeps only what was gained since the last read instead of every line of the day.
- The Overview's traces now count today's lines from every read of the ledger, so requests that ended while the request stream was reopening are no longer missed.

🔧 Changed
- The Overview's traces no longer run their own separate read of today's lines when the request stream opens — a single read of the ledger's tail now feeds them.

## [0.2.2] - 2026-10-17

🔧 Changed
- The dashboard keeps one shared store of sessions, fed once per read of the ledger, that the List, the Log, a session's page and its points all read — the same session now tells the same story everywhere.
- The Log's Requests table builds its lines on demand from the read instead of copying them each look — far less memory and work on busy days.
- The Log lets go of days its tables no longer show, and re-reads them only if needed — memory stays flat as you scroll back and return.
- Ledger lines decode once into compact held requests, with repeated names shared — a fraction of the previous footprint.
- A session's page keeps what it tallies of sealed requests and folds in only the recent ones — pages on long sessions stay fast.
- Reads of today's or a day's lines no longer hold each line's raw JSON.
- A read of a single session decodes only that session's lines, even on a busy day.

🐛 Fixed
- Opening a turn on a session's page now reads its requests in the background and shows "loading…" instead of stalling.
- A request sent just after midnight no longer makes the dashboard re-read the whole previous day at every look.

## [0.2.1] - 2026-10-16

✨ Added
- GRAPHS can draw a burn-down — press `v` to flip every chart between the burn-up and the burn-down, which shows room left falling from full, where each window is heading, and ✕ where it runs out; the choice is kept.
- By account from 150 columns, GRAPHS charts every account beside its USAGE block, and the pool's charts sit beside Σ pool.
- Pages say "loading…" in their heading while a read of the ledger or readings is under way, including a session's page as it opens.
- The `dashboard` help now lists every page's keys, generated from the same source as the in-app help so the two never drift.
- The router now records a limit lifting early, and the Log's limit and cap events show windows that joined after they began.

🔧 Changed
- Where some accounts' plans aren't known, "against its price" is shown over the plans known, e.g. "4.4× its $92 · 2 of 3 plans known".
- Quota checks are worth nothing and a model used only for quota checks no longer appears in any view.
- A move on a model the price table can't price now says "unpriced" instead of leaving its cost blank.
- Session and turn rows now add up to the cent against the session's total.
- Runway marks room with a full cell, and the pool's lane draws a line along its foot where no account has room.
- Runway's words say "lifts" for a hold that another holds on past, and "back" only for the last.
- COMING UP names an account back from a refused token.
- Detail's list fits its name column to the account names, and the chosen row shows which of the list and SESSIONS holds the focus.
- When the router stops answering, sessions in flight are shown as last known, faint, rather than as working now.
- The Switchboard's cords no longer cross, and its chosen call lights only its own columns.
- A plan is priced from the ledger's first day where the ledger began part-way through the period.

🐛 Fixed
- Short terminals no longer cut the routing card's keys, and the Year, Weeks, Days and Switchboard scroll when they don't fit.
- The Switchboard no longer cuts an account's calls when scrolling.
- Traces and rates no longer run under the theme picker while it's open.
- A request's row in the Log stays put as its line is filed, and a request's line is no longer lost when it was filed on the day before.
- A session's page no longer rebuilds on every tick, and opening one no longer reads other sessions' days.
- A week-long session's page and Runway's lanes are much faster to judge.
- A cap or limit lifted by a reset made by hand now ends at the reset rather than at the window's old reset time.

## [0.2.0] - 2026-10-15

The dashboard, redesigned to be read at a glance: six tabs, each account's usage and routing on one screen, every request on record, and a page for each session.

✨ Added
- `switchboard dashboard` is a command of its own, on six tabs: the Overview, Accounts, History, Sessions, Runway and the Log.
- The Overview shows every account's windows, how the router stands with each, its sessions, what's coming up and what it did lately, in sections you show and hide.
- Accounts compares every account side by side for a period, and shows one in depth: its windows, use by model, the last six weeks, and its plan against what its use was worth.
- History shows the last 12 months a day at a time, each account's weeks, each day's use, and tokens by day, week or month, as ccusage does.
- Sessions draws each session corded to the account it runs on, its requests travelling the cord, and lists today's sessions.
- Runway shows when each account has room, over the next day or the week, and steps back through past days and weeks.
- The Log shows every request and every router decision as they happen, with a details card, a filter and a find, and looks back through earlier days.
- A session's page tells one session's story: its requests over time, each move and what it cost, the accounts it ran on, and its turns.
- Routing from the dashboard goes through one picker, `p`, and every pin waits for you to confirm it.
- `?` on any page shows every key that works there; the mouse picks tabs, rows and keys.
- Under 100 columns the dashboard takes a phone's layout.
- `usage` prints a redesigned block, by window or with `[usage] by = "account"`.
- The router's events record when each window joined a limit or a cap, and a session's moves name their model.

🔧 Changed
- Every view and every JSON verb reads the same judgement of each account, so the dashboard, `status`, `sessions` and `history` always agree.
- The README is a short front page with a tour of the dashboard; the depth moved to `docs/`.

🐛 Fixed
- A new session's account is chosen again once the probes it waited on land, so it never goes out on readings older than a probe that just came in.
- An account at its weekly limit no longer records a false 5-hour reset at every probe.
- A clock change no longer moves when a day's files are kept and compressed.

## [0.1.6] - 2026-10-11

🔧 Changed
- `events --follow` picks up exactly where the listing ends — no line is printed twice or missed.
- The dashboard's COMING UP hides window run-outs and resets for windows no card shows.
- The dashboard's LOG words a token swap as "had a new token".
- A router restart now lets `/stream` readers finish writing what they were told before the control API closes.
- Pricing table refreshed as of 11 October 2026, with Claude Sonnet 5.5's cache-read price change on 7 October applied.

✨ Added
- Claude Haiku 5.5 pricing and version listing.

🐛 Fixed
- A request is no longer treated as having a refused token when the account has since moved to a new token — the account isn't wrongly barred.
- Failed probes sent on a token an account has since replaced no longer count against it — they log at debug and leave its error state and backoff alone.
- A prime's verdict is now judged by when the last probe the account took anything in from ended.
- A request the router reroutes after a new-token 401 is no longer counted as a refusal of the request by every account.
- An unreadable request ledger directory is warned about once, rather than every round.

## [0.1.5] - 2026-10-11

✨ Added
- `switchboard sessions` lists today's sessions with their account, model, state, requests and API-price worth, and `sessions <id>` shows one session's page — its accounts, moves, turns and totals.
- `switchboard events` lists what the router decided and noticed, with `-f` to follow new events as they're filed.
- `history` now totals each account over the period, with plan cost against worth, each week's peaks, and a verdict on whether you have as many accounts as your use needs.
- `history --windows` prints every window's readings over the days asked for.
- Set `plan` on an account and `[prices]` for plans and models in the config to price worth against what you pay.
- `week_starts` config key sets the day calendar weeks start on.
- The router now probes accounts on its own rounds — any account nothing has read in half an hour, and each account 5 minutes before its week resets — so readings stay current without a dashboard open.
- The status document now includes each window's even pace and allowance, the pool of room new sessions can go to, and what's coming up.

🔧 Changed
- `status`, `usage`, `sessions`, `requests`, `history` and `events` print JSON by default whenever output isn't a terminal, with `--json` and `--pretty` to choose the form either way.
- `usage --pretty` prints the dashboard off a terminal, without colour unless `CLICOLOR_FORCE` is set.
- The `history` request count now counts messages only, leaving out Claude Code's quota checks and token counts.
- Day summaries now cover every account the readings history read that day, including days with no requests, so a quiet day keeps a week's peak.
- Request ledger files are no longer pruned before their day's summary is written.
- The skill now teaches Claude the new data verbs.

🐛 Fixed
- A token replaced or newly added now resets an account's probe backoff, so its readings resume at once.
- Readings that arrive late from a window that has since reset no longer count toward the new run's rise.

## [0.1.4] - 2026-10-09

✨ Added
- Request ledger lines now record what Claude Code says of each request — the prompt it serves, its class (main, subagent, compaction and so on), the subagent that sent it, compaction triggers and tool-call durations.
- `claude` started by switchboard now sets `CLAUDE_CODE_GATEWAY_HINT_HEADERS=1` so the router receives those details, unless your environment already sets it.
- The router's request stream now carries each request's prompt, class and agent id.
- `plan` on an account (`pro`, `max5x` or `max20x`) and a `[prices]` table in the config — set plan prices and override per-model token prices.
- `week_starts` config key — choose the day the dashboard's calendar weeks start on, Monday by default.
- `switchboard history` reports when the config's prices stand in place of the built-in ones, and `--json` gains `prices_from_config`.
- The dashboard can now follow the request ledger, readings history and router events as they grow, reading only what each file gained — groundwork for the redesigned views.
- The price table now carries plan prices and a model version table for naming models, Opus 5.5 for example.
- Cache-write cost can be priced on its own — the cost of the context a session rewrites when it moves accounts.

🔧 Changed
- Account day summaries now record session ids, rises and resets of each window with the use before each, and the minutes spent at the cap and at a limit.
- Router events are filed in an `events-<date>.jsonl` file beside the ledger, kept and compressed like the ledger's, so they outlast a restart.
- Config errors now hide anything token-shaped in the key as well as the value.

## [0.1.3] - 2026-10-09

✨ Added
- The router now keeps a persistent record of its events across restarts, with a reader that merges each event's versions back together.
- Usage readings now include extra usage — its status, how much is used and when it resets — and carry it through probes, the state file and the status document.
- New "cap" events tell when an account reaches its reserve, and the sessions that cap moved are counted on it.
- Pin and unpin events record who set or cleared routing (CLI or dashboard), for the global pin and for a session's own.
- Moves forced off an account now name what held the request back — a limit, a reserve or a refusal — and are linked to the event that counted them.
- "Room again" events list the windows that had held an account back.
- Day summaries in the request ledger now record session ids, how far each window rose, resets, and the minutes each account spent at its cap and at a limit.
- Sessions report the directory they were started in and whether a request is asking or answering.

🔧 Changed
- Refusals that renew while one is in force now join the same event, and moves they forced are counted on it.
- The `requests` command now needs a config, since it summarises days with each account's caps.
- Older request-ledger summaries are rebuilt once from their lines, so they gain the new fields.

## [0.1.2] - 2026-10-08

✨ Added
- `switchboard requests` lists the routed requests from the request ledger — filter by session or account, start from a day, a time or "3h ago", and read it as JSON.
- `switchboard history` shows each day by account and model with requests, tokens, sessions, moves, limits reached and highest window use.
- `history` prices every model's usage at Anthropic's API rates, shown as "worth" in US dollars — models the price table doesn't know show as unpriced, never free.
- The router writes a summary of each finished day beside the ledger's lines, kept for good even after the lines are pruned.
- `keep = "forever"` for `[history]` and `[ledger]` — a day's files are never removed.
- The skill teaches Claude about `requests` and `history`, so agents can look back at past use.

🔧 Changed
- The readings history and the request ledger now keep 400 days by default, up from 14 and 90.
- `keep` accepts any number of days from `8d`, no longer capped at `400d`.
- Token counts show in millions and billions as well as thousands.
- Day boundaries follow the local clocks, including days that begin or skip hours when summer time starts, in the dashboard's charts and in the new commands.

🐛 Fixed
- A token pasted as a command, a flag value or an argument is shown as `[redacted]` in error messages instead of being repeated.
- A day's files compressed while being read no longer lose lines.

## [0.1.1] - 2026-10-07

✨ Added
- Request ledger — the router writes one JSON line per routed request (session, directory, model, account, why it was chosen, status, timings, request shape, answer, token usage and rate-limit headers) to a file a day under `ledger/`, never holding message content or tokens.
- `[ledger] keep = "90d"` config key sets how long the ledger's day files are kept; they're compressed after two days.
- `switchboard run` tells the router which directory Claude Code started in, shown with `~` for your home, so ledger lines carry it.

🔧 Changed
- The router strips every `X-Switchboard-…` header before sending a request upstream, so the API never sees one, including those a newer `run` sends.
- Stopping or restarting the router now cuts off requests still running after 30 seconds and gives them 5 more to unwind, so their ledger lines and state changes are kept.
- Dashboard themes and docs no longer reference Portal.

🐛 Fixed
- A request whose body can't be read now gets a proper error and a ledger line, instead of going unrecorded.
- Answers with an overlong event line no longer stop token counting for the rest of the stream.
- A day file left ending in a half-written line is closed off before new lines are appended, so neither line is lost.

## [0.1.0] - 2026-10-03

✨ Added
- A redesigned dashboard: a card per account with big-digit readouts, charts and a heading summing up the router, its sessions, where new sessions go, room left and what's coming up.
- Three dashboard views, switched with `tab`: Accounts, Sessions (a switchboard of cords from each session to its account, with a live log) and Runway (when each account has room, over the day or the week).
- Card charts you cycle with `g` — a burn-down, a burn rate or an hourglass — and `w` to choose which window each card features.
- Flip a card (`space`, or `s` for all) to see its sessions, pick one out with the arrow keys and pin it to another account with a digit key.
- Live request tracking in the dashboard: pulses along cords as requests go out, answers stream back with token counts, and refusals bounce back red.
- Dashboard themes: built-in `nord`, `tokyo-night`, `tokyo-night-day`, `amber`, `exchange` and `terminal`, a live theme picker on `t`, light/dark pairs chosen by the terminal's background, and support for your own `.theme` files.
- A `?` help panel listing every key and what the dashboard's glyphs mean.
- `GET /history` and `GET /stream` on the router, serving the usage history and a live stream of request events that feed the dashboard.
- The router now keeps a list of recent events — sessions started and moved, limits, pressure, refusals, primes, restarts — shown in the dashboard and the status document.
- `[history] keep` config option sets how long the readings history is kept (8d to 400d, default 14d).
- Readings history files are compressed once their day ended two days ago.
- Animated demos and stills for the README, recorded from scripted scenarios with the new `capturetool`.

🔧 Changed
- Reserves are now opt-in on every account, the primary's included — with none set, the router runs every account to its limit.
- `usage` printed once draws the full Accounts view, with its charts, in your chosen theme.
- The dashboard remembers your view, featured window, chart style and theme between runs.
- The dashboard's colours are brought down to what the terminal shows, and `NO_COLOR` draws it with no colour at all.
- README rewritten to lead with tracking and routing usage across accounts.

🐛 Fixed
- Router restarts no longer leave a connecting launcher hanging while it stops.
- A config file caught half-saved no longer causes a refused or premature restart.
- A projection no longer reports a window running out when it only reaches its limit just as it resets.

## [0.0.6] - 2026-09-30

🔧 Changed
- `switchboard usage` prints the status document as JSON when its output isn't a terminal, such as in a pipe or an agent's shell — data instead of a dashboard's boxes and bars.
- The switchboard skill now points agents to `switchboard status --json` for usage instead of the dashboard.

✨ Added
- `switchboard status --refresh` (`-r`) — has the router read every account it may first, waiting up to ten seconds, so a limit reset by hand shows up straight away.

## [0.0.5] - 2026-09-30

✨ Added
- Pressure awareness for the 5-hour window — the router watches each account's recent rate of use and, when one would run out before its window resets, sends new sessions to the best of the others; running sessions and pinned sessions stay put.
- Readings history — each change to an account's window readings is appended to a daily file under `history/` in the state directory, kept for 14 days, so you can look back at how your accounts were used.
- Recent rates survive router restarts — on startup the router reloads the last readings from the history.
- `status` and `usage` show when an account is under pressure, with when it runs out and the rate it goes by (`under pressure: runs out ~18:21`).
- Projections use the last 30 minutes' rate when that has a window running out sooner, labelled `(last 30 min)` — a burst of use shows at once.

🔧 Changed
- Prime slots fall on ten-minute marks, matching where the API actually starts windows, so the schedule shows real resets (two accounts now prime at 04:10 and 06:40, not 04:15 and 06:45).
- Primes now go 5 seconds after their slot, so they land within the slot's ten minutes even when the Mac's clock runs slightly ahead.
- "Best next" and the router's choice of account both pass over accounts under pressure while another isn't.
- The log notes when a choice passed over an account for pressure, and the choice's reason says so.

🐛 Fixed
- A window you reset by hand on claude.ai is now recognised — its marker and projection measure from the reset rather than the window's start.
- A limit reached before a hand reset no longer sticks — the request is sent again on the same account instead of moving the session away.
- Stale readings from requests sent before a hand reset no longer put the dropped use back.

## [0.0.4] - 2026-09-30

✨ Added
- In-place router restarts — the router replaces itself with its new binary in the same process and hands over its listening sockets, so requests made during a restart wait a moment instead of being refused.
- `POST /restart` on the router's control API — asks a running router to restart once its in-flight requests finish, and reports whether it will restart in place.

🔧 Changed
- `switchboard service restart` now asks the router to restart in place and says which way it will go (`it restarts in place` or `launchd starts it again`) — older routers still stop and are restarted by launchd.
- Config, upgrade and time-zone changes now trigger an in-place restart rather than an exit, so launchd no longer has to start an upgraded binary afresh, which macOS has been seen to refuse.
- A router whose binary is briefly missing during `brew upgrade` retries for a couple of seconds before falling back to exiting for launchd.

🐛 Fixed
- `service restart` now refuses with a reason for a router run by hand or one whose config isn't valid, instead of stopping it with nothing to start it again.
- A stop signal received while the router is finishing its requests to restart now stops it immediately instead of restarting.

## [0.0.3] - 2026-09-30

🐛 Fixed
- Removing an account no longer strands running sessions — sessions holding a removed account's token stay routed as the primary's for a week.
- A request refused by every account it went out on no longer bars accounts or moves its session — the refusal says more about the request than the accounts.
- Sessions whose request was refused now return to the account they were on before it.
- Once every account has refused a request, it isn't tried again elsewhere, and Claude Code gets a 502 giving the API's actual reason.
- Per-request refusal tracking means one request taking back its refusals no longer erases those placed by other requests.
- `best next` now respects the global pin — it shows where a new session would actually go.

✨ Added
- `switchboard status` and the dashboard report a pending router restart — with the reason, since when, and requests in flight — e.g. `restart due (config changed)`.
- `switchboard service restart` is now the pointed-to way to apply a pending restart immediately instead of waiting for a quiet moment.
- `switchboard accounts remove` reports which account becomes primary when the primary is removed, and warns if the new primary has no usable token.

🔧 Changed
- Removed-account tokens are kept only as SHA-256 hashes, and are restored to the account if it's configured again.
- A router started by hand with `serve` now tells `status` to run `serve` again to take up the restart.

## [0.0.2] - 2026-09-30

✨ Added
- Pin several accounts at once with `switchboard pin work side` — new sessions go to the best of them until all are out, and the dashboard's `1`–`9` keys now toggle accounts in and out of the pin.
- `switchboard usage --refresh` (`-r`) has the router read every account it may first, so a limit you reset by hand on claude.ai is seen at once.
- The router notices the Mac waking from sleep and sends requests upstream on fresh connections, so connections a sleep left dead no longer fail requests.
- The router restarts itself when the Mac's time zone changes, so the priming schedule keeps to the clock.
- Token files can be links to files kept elsewhere — switchboard writes a token through the link to where it leads.

🔧 Changed
- Accounts are primed 5 seconds after their 5-hour window resets, whether or not they were in use, so a prime always lands after the reset.
- Accounts that can take no request (limit reached, week spent, token refused) are no longer primed, and are probed instead so a manual reset is noticed.
- Account ids that differ only in case are refused, as macOS would give them one token file.
- The dashboard keeps showing the router's last view, saying since when, when the router stops answering, rather than probing every account at once.
- Usage readings off responses and repeated use of a session are saved to disk at most once a minute instead of every second or so.
- `claude` looks a moment later at a token file it finds empty before counting the account as having no token.
- `claude` version checks run with the real Claude Code's own directories first on `PATH`, and no longer hang on a CLI that leaves a process running.

🗑️ Removed
- `accounts remove` no longer deletes the file a linked token file leads to — only the link goes, and the command says so.

🐛 Fixed
- A 429 without usage headers is passed straight to Claude Code instead of being treated as the account's limit, retried or replayed.
- A session is remembered only once a request of it succeeds, so `claude --resume`'s startup quota check no longer leaves a stray assignment.
- A limit lifted early — by a manual reset or a request that then succeeds — is now noticed instead of holding the account back until its stated reset.
- A wrapper named `claude` that `exec`s switchboard, or another build of switchboard, no longer makes it start itself in a loop when looking for the real Claude Code.
- Repeated warnings about an ignored pin are logged once per session and account rather than on every request.
- Installing the service retries when launchd is still finishing unloading the old one, avoiding spurious "Input/output error" failures.
- Request failures that predate a wake from sleep no longer count against the router's health.
- Unknown log names are redacted in the error `switchboard logs` prints.

## [0.0.1] - 2026-09-29

Initial release.
