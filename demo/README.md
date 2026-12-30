# The README's demos

Records the animated clips and stills in the project README, `art/*.webp`, by playing scripted
scenarios through the real dashboard, or drawing the fixtures named after its signed-off frames:
`cmd/capturetool --scenario` and `--fixture`, the visual capture harness's tool (see
`testdata/vhs/README.md`), build the dashboard's watch model through `watch.New`, as
`switchboard dashboard` does, with every seam faked. It never dials the router, probes, touches the
network, or reads or writes the real config, themes, state, prefs or tokens, so nothing needs a
container, and it's safe to record beside a live router.

Every tape draws the dashboard in `tokyo-night`, capturetool's `--theme`, in a terminal of Tokyo
Night's own colours, its `Set Theme`; the themes clip and the theme stills draw the others.
A scenario drawn in a dark theme plays with a pair picked: that theme for dark, and
`tokyo-night-day` for light.

```bash
demo/record.sh                # every tape: record it, then make its art
demo/record.sh routing help   # the tapes named
```

## What's recorded

| Tape | Scenario | Size | Art |
|---|---|---|---|
| `tour` | `routing` | 160 × 37 | `art/tour.webp`, `.mp4`: the README's lead: a tour of the dashboard's pages, a moment on each, Sessions' List and Trends' YEAR among them |
| `routing` | `routing` | 160 × 37 | `art/routing.webp`, `.mp4`: the routing card in `docs/dashboard/routing-card.md`, the Overview, then the card pinning new and running sessions to side |
| `dashboard` | `dashboard` | 160 × 37 | `art/dashboard.webp`, `.mp4`: one account's Overview, its cards on Trends, then Runway's week |
| `themes` | `routing` | 160 × 37 | `art/themes.webp`, `.mp4`: the themes card over the Overview, the dashboard redrawn in seven of the built-ins, dark then light, from tokyo-night |
| `repatch` | `repatch` | 160 × 37 | `art/repatch.webp`, `.mp4`: Sessions as personal reaches its limit |
| `runway-week` | `routing` | 160 × 37 | `art/runway-week.webp`, a still: Runway over the week |
| `graphs` | fixture `graphs-160x37` | 160 × 37 | `art/graphs.webp`, a still: Trends' burn-down cards, a card an account over its week, two a row |
| `phone` | `routing` | 52 × 36 | `art/phone.webp`, a still: the Overview at 52 × 36 |
| `help` | `routing` | 160 × 37 | `art/help.webp`, a still: the Overview's help |
| `accounts-compare` | fixture `accounts-compare-160` | 160 × 37 | `art/accounts-compare.webp`, a still: Accounts' Compare over this week |
| `trends-year` | fixture `trends-year-173x53` | 173 × 53 | `art/trends-year.webp`, a still: Trends' YEAR, BY MONTH and MODELS BY DAY |
| `log-requests` | fixture `log-requests-160` | 160 × 37 | `art/log-requests.webp`, a still: the Log's Requests |
| `session` | fixture `session-turn-opened-160` | 160 × 37 | `art/session.webp`, a still: a session's page, a turn opened into its requests |
| `overview` | fixture `overview-default-160` | 160 × 37 | `art/overview.webp`, a still: the Overview |
| `sessions` | fixture `sessions-switchboard-160` | 160 × 37 | `art/sessions.webp`, a still: Sessions' Switchboard |
| `pools` | fixture `overview-acme-160` | 160 × 37 | `art/pools.webp`, a still: the Overview of Acme, a client's pool, its title row naming it |
| `projects` | fixture `projects-173x53` | 173 × 53 | `art/projects.webp`, a still: Projects over this week, the chosen project in full under the list |
| `sessions-list` | fixture `sessions-list-160` | 160 × 37 | `art/sessions-list.webp`, a still: Sessions' List, this week's sessions as a log |
| `claude` | fixture `usage-160` | 160 × 14 | `art/claude.webp`, a still: usage's printout, every account's windows with their use, pace and resets, as Claude reads them |
| `staggered-resets` | fixture `log-events-160` | 160 × 37 | `art/staggered-resets.webp`, a still: the Log's Events, each account primed in turn, its 5-hour window resetting at a time of its own |
| `notifications` | `repatch` | 160 × 37 | `art/notifications.webp`, a still: the Overview once personal has reached its 5-hour limit, LATELY telling of it and the 2 sessions moved to side |
| `theme-picker` | `routing` | 160 × 37 | `art/theme-picker.webp`, a still: the themes card over the Overview, drawn in rose-pine-dawn |
| `theme-tokyo-night` | fixture `overview-default-160` | 160 × 37 | `art/theme-tokyo-night.webp`, a still: the Overview in `tokyo-night` |
| `theme-tokyo-night-day` | fixture `overview-default-160` | 160 × 37 | `art/theme-tokyo-night-day.webp`, a still: the Overview in `tokyo-night-day` |
| `theme-nord` | fixture `overview-default-160` | 160 × 37 | `art/theme-nord.webp`, a still: the Overview in `nord` |
| `theme-nord-wave` | fixture `overview-default-160` | 160 × 37 | `art/theme-nord-wave.webp`, a still: the Overview in `nord-wave` |
| `theme-horizon` | fixture `overview-default-160` | 160 × 37 | `art/theme-horizon.webp`, a still: the Overview in `horizon` |
| `theme-gitlab-dark-grey` | fixture `overview-default-160` | 160 × 37 | `art/theme-gitlab-dark-grey.webp`, a still: the Overview in `gitlab-dark-grey` |
| `theme-terminal` | fixture `overview-default-160` | 160 × 37 | `art/theme-terminal.webp`, a still: the Overview in `terminal` |
| `theme-amber` | fixture `overview-default-160` | 160 × 37 | `art/theme-amber.webp`, a still: the Overview in `amber` |
| `theme-exchange` | fixture `overview-default-160` | 160 × 37 | `art/theme-exchange.webp`, a still: the Overview in `exchange` |
| `theme-catppuccin-latte` | fixture `overview-default-160` | 160 × 37 | `art/theme-catppuccin-latte.webp`, a still: the Overview in `catppuccin-latte` |
| `theme-catppuccin-mocha` | fixture `overview-default-160` | 160 × 37 | `art/theme-catppuccin-mocha.webp`, a still: the Overview in `catppuccin-mocha` |
| `theme-github-dark` | fixture `overview-default-160` | 160 × 37 | `art/theme-github-dark.webp`, a still: the Overview in `github-dark` |
| `theme-github-light` | fixture `overview-default-160` | 160 × 37 | `art/theme-github-light.webp`, a still: the Overview in `github-light` |
| `theme-gitlab-light` | fixture `overview-default-160` | 160 × 37 | `art/theme-gitlab-light.webp`, a still: the Overview in `gitlab-light` |
| `theme-gruvbox-dark` | fixture `overview-default-160` | 160 × 37 | `art/theme-gruvbox-dark.webp`, a still: the Overview in `gruvbox-dark` |
| `theme-gruvbox-light` | fixture `overview-default-160` | 160 × 37 | `art/theme-gruvbox-light.webp`, a still: the Overview in `gruvbox-light` |
| `theme-nord-light` | fixture `overview-default-160` | 160 × 37 | `art/theme-nord-light.webp`, a still: the Overview in `nord-light` |
| `theme-rose-pine` | fixture `overview-default-160` | 160 × 37 | `art/theme-rose-pine.webp`, a still: the Overview in `rose-pine` |
| `theme-rose-pine-dawn` | fixture `overview-default-160` | 160 × 37 | `art/theme-rose-pine-dawn.webp`, a still: the Overview in `rose-pine-dawn` |

## The scenarios

A scenario, in `internal/capture/scenarios.go`, is a world the signed-off frames draw, as the
router stands at the scenario's start, and its cues: what the router does from then, a request at
a time, each at its offset in seconds from the start. The world has the accounts, a year of
readings, today's requests, the router's events, the sessions routed with their directories and
the requests in flight, so a demo draws what the frames do. There are three: `routing`, the auto
world from 14:42:07, three accounts routed among; `dashboard`, work alone; and `repatch`, the
limit's world from 16:05:26, personal about to reach its limit. The tour, the themes tape and the
stills not drawn from a fixture play `routing`, but the notifications still, which plays
`repatch`. The world is built before the clock starts, so a
cue at 2.5 seconds plays 2.5 seconds after the tape's first frame. A cue names its session and
model, and how its answer comes: `brief`, `steady`, `long` or `lengthy`, from a short reply soon
to a long one streaming a while.

```go
starts(2.5, idB3E9, opus, "~/Code/cli", long), // routing: a new session in ~/Code/cli, sent where new sessions go
asks(17, id41E0, sonnet, steady),              // routing: 41e0's next request: with the pin on side, it goes there
reaches(14.5, id41E0, opus, steady),           // repatch: the request that hits personal's 5-hour limit
```

The fake router carries each cue out by the real one's rules, but for scoring the accounts: the
best, where new sessions go, is the one the world names, and of the accounts a pin names, it
takes the best where the pin names it, else the first with room. It sends a request where its
session is, or where the session's own pin, a pin that moves running sessions, once, or an
account with no room sends it, the session moving with it; reads each answer's use off it for its
account, as a reading of each of its windows; and tells its request stream of it all, `sent`,
`first`, `progress`, `done`, `limited`, `moved`, as the router's `GET /stream` does, a reader
joining told first of the requests in flight. Its status document, its sessions and its readings
stand at every read as the cues have played up to then, the events joining LATELY as they come.
Pins the keys give it, `space` and `m` on the routing card, say, play in from when they're given,
and tell the router's `pin` and `auto` events, as the router does for a pin set from the dashboard.

A scenario's own requests write no ledger line and no line of the events file: they reach the
dashboard through the request stream, the readings and the document's events. The world's lines
stand as they were, so the Log draws the scenario's requests from the stream alone, without the
tokens and tools a line would give them, and a session's page draws the world's turns. The tour
shows the two first, while the stream the Overview holds open has told of every request: a page
without it, such as Accounts' or Runway's, lets the stream go, and a request that ends
meanwhile, its line never coming, the Log and a session's page draw as lost, `no answer: the
router went away`, once it opens again. Their stills, with Accounts' Compare, Projects,
Sessions' List and Trends' YEAR, draw the fixtures named after the signed-off frames,
`capturetool --fixture`, as capture's tests hold them to the frames. A fixture is a moment whose
timers never fire, so its tape waits for the screen, then shows it.

The dashboard runs as it does live: its clock reads the scenario's start as it starts and runs on
in real time, and its timers fire, so bars ease, pulses travel the cords and highlights fade. A
scenario plays the same way every time: its router does what its cues say, when they say. Two
things vary a little from one recording to the next: when the dashboard shows a change to the
router's document, as it looks at it every 5 seconds, as it does live, which can put it a second
either way; and the moment each key comes, by the milliseconds vhs takes to type it. Each key
pressed is shown at the bottom right of the screen for a moment, as a keycap, so a reader sees
what was typed: the capture tool draws them, not the dashboard.

Each tape runs the capture tool under `TZ=UTC`, as capture's tests draw the frames, so the art
doesn't depend on the recording machine's zone, and no zone where the frames fail, or where the
week crosses a change of the clocks, reaches it.

The keys are the tape's, timed to the cues: a tape's comments say which, and each scenario's cues
say which keys they're timed against. Change a cue's moment and the tape's sleeps follow it.
`go test ./internal/capture` plays every scenario at its tape's size, with its tape's keys at
their times.

## How a tape becomes art

`record.sh` builds the capture tool into `demo/out/`, runs each tape through vhs, and hands its
frames to `finalize.sh`, which makes the art:

- **The frames, not a video.** vhs writes every frame it shows to `demo/out/<name>/`, as the
  terminal drew it. A video's compression shifts every pixel a little from frame to frame, which an
  animated WebP then stores whole; from the frames themselves it stores only what changed,
  losslessly. The lead clip, about 35 seconds at 30 frames a second, is about 750 KB.
- **The art.** For a clip, an animated WebP, which GitHub shows inline, at the frames' 30 a
  second, and an H.264 MP4 of the same frames; for a still, a lossless WebP of the last frame.
  Each frame is set in a margin of its own canvas, as the themes card changes it.
- **The size.** JetBrains Mono at 17px makes a cell 10 × 22 px, so the 160 × 37 clips are
  1648 × 862 with their margin: twice the 840 px the README shows them at, so a high-density
  screen draws them sharp.
- **The colours** are the themes' own: nothing is graded.

`demo/out/` is remade each time and never committed: `art/` is.

## Setting up

```bash
brew install vhs ffmpeg webp
ls ~/Library/Fonts /Library/Fonts | grep JetBrainsMono-Regular
```

vhs records a tape's frames into a directory of its own under `$TMPDIR`, then moves it to the
tape's `Output`. Where `$TMPDIR` is on another volume than the repository, the move fails without
a word, and no frames come: `record.sh` gives vhs a `TMPDIR` in `demo/out` for that.

vhs drives a headless browser that connects to `ttyd` over loopback, which an agent's sandbox
refuses: run `record.sh` with the sandbox off, as `testdata/vhs/README.md` says.
