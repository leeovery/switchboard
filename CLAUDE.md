# CLAUDE.md

Guidance for Claude Code working in this repository.

Switchboard is a local router for Claude Code. It spreads sessions across several Claude
subscriptions, records every request, and shows where the usage stands, in a terminal dashboard, in
verbs that print JSON for agents, and through a skill that tells Claude about it.

- The design is kept with Ledger, in `.ledger/`: `product.md` is the index of what's decided, area by area.
  `specs/built/design.md` is the spec switchboard was built from until 1.5.0, in detail and frozen. Where it
  differs from a decision or the code, the decision or the code holds.
- switchboard ships through press: its config is `.press.toml`, and an agent runs `press agent`
  before changing its release.
- `README.md` is the front page, and `docs/` the user's guide: the dashboard, how it works, commands, configuration, reference and troubleshooting. What might be built is in `.ledger/roadmap.md`.

## How it fits together

- **The request path:** `claude`, linked to switchboard, starts the real Claude Code pointed at the
  router (`launch`). The `router` picks each request's account (`score`), swaps in its token
  (`tokens`), replays a request a limit refuses on another account, and reads every answer's usage.
  What's Claude's own, the paths, headers, model families and probes, sits in `claude`, behind the
  router's seams. The router restarts in place across upgrades (`handover`).
- **What it records,** each a file a day (`dayfile`) in the state directory: every window reading
  that changed (`readings`), every request without its content, and each day's summary
  (`ledger`), and the router's events (`events`). Logs go to `router.log` and `cli.log` (`logs`).
- **Reading it back:** `status` builds the status document and its `Moment`, the one judgement of
  every account at a moment. `views` builds each view's data from that, the router's sessions and
  request stream, and the recorded files: one function a view, read alike by the dashboard and the
  verbs. `prose` words every plain value.
- **Pace:** `pace` judges how fast each pool uses its week against the most it can take, which
  `forecast` plays, and what each long-running session is to come to. The router keeps one for each
  pool (`paces`, `pacing`), the hook tells a session (`hooks`, `cli`), and `switchboard pace` shows
  it, built and worded in `views` (`poolpace`, `pacesince`).
- **Its own files:** `identity` makes each account's and pool's id and keeps the accounts record,
  `idmove` moves the record onto those ids and to pools, `routercopy` keeps the router's own copy of
  the binary, and `filestate` tells whether a file has changed.
- **Showing it:** `dashboard` draws (Lip Gloss), `dashboard/watch` runs it (Bubble Tea), `theme`
  colours it, and `swipe` reads which way the Mac scrolls. `cli` holds the commands, kept thin.
  `setup`, `accounts`, `service`, `skill`, `hooks` and `shell` install and manage; `hooks` owns
  switchboard's hooks in Claude Code's settings, kept up to date as the router starts, and what each
  says: a session that didn't start through switchboard is told. `setuptoken` makes an account's
  token by running `claude setup-token` on a terminal of its own and reading it off the screen.
  `shell` writes switchboard's file for each shell and the line that loads it, and asks the user's
  login shell which `claude` it runs.
  The guidance Claude follows is `internal/skill/guide.md`, which `switchboard agent` prints; the
  installed skill only says to run it.
- **One owner per fact.** Each fact is worked out once, in `status` or `views`, and every tab and
  verb reads it there, never again in a drawing package or a command. The guards hold it
  (`status/guard_test.go`, `views/guard_test.go`, `prose/guard_test.go`, built on
  `internal/sourcecheck`). A guard that fails is telling you where the fact belongs.

## Gates

While working, run these with the tests of what you changed alone, without the race detector, as
`scripts/test-isolated --quick ./internal/views/...`. Before you hand the change over, run once
without `--quick` those of its packages that start goroutines, use `sync` or are shared between
goroutines. Once a change is finished, before its PR is marked ready and before merging or pushing
to main, run them all on the whole, each passing clean. `scripts/gate` does, the detector on, in
some 55 core-minutes, 25 of them `dashboard`'s and `views`', and records a clean tree that passes,
so a release finds the record and doesn't run them again (`scripts/gated`, mint's `pre_tag`). In an
orchestrated change that whole run is the orchestrator's, on the merged whole; its implementers run
what they changed.

```bash
gofmt -l .               # must print nothing
go vet ./...
scripts/test-isolated    # every test, isolated, race detector on but for capture's: see Test isolation
golangci-lint run        # standard linters plus modernize (.golangci.yml)
go build ./...
```

## House rules

- **Go 1.27, standard library first.** A new dependency needs a stated reason in its PR. The
  expected ones: `spf13/cobra` for commands; `charm.land/bubbletea/v2` and `charm.land/lipgloss/v2`
  for the dashboard, with `charmbracelet/colorprofile`, `charmbracelet/x/ansi`,
  `charmbracelet/x/term` and `charmbracelet/ultraviolet`, whose types Bubble Tea passes a
  terminal's reports of light and dark on as; `BurntSushi/toml` for config; `golang.org/x/sys` for the system calls
  `syscall` lacks; and `golang.org/x/text` to compare folders as macOS does. No helper or utility
  libraries: no `samber/*`, no `testify`, no `lo`.
- **Layout:** `cmd/switchboard` holds `main`. Everything else lives under `internal/`, one package
  per concern.
- **Tests:** the standard `testing` package, table-driven where cases differ only by data, and
  isolated as Test isolation says.
- **Errors:** wrap with `fmt.Errorf("…: %w", err)`. Handle an error once: log it or return it,
  never both.
- **Logging:** `log/slog`, through `internal/logs`.
- **Comments are rare and earned.** Write one only where someone could break something, or misuse a
  declaration, by not knowing it: how something outside our code behaves (macOS, Claude Code, the
  API, a terminal), why code that looks wrong, slow or roundabout is right, what a caller must do or
  can't assume, such as which lock is held, what nil or zero means if it would be guessed wrong, or
  a unit. Give that fact alone, in one or two short sentences, once, where someone would edit it.
  Never what the name, the signature, the body, a message or a test's name says, and no doc comment
  for its own sake, exported or not. In tests, only a fixture's deliberate oddity, and the sum
  behind a number a reader couldn't work out. `internal/sourcecheck/comments_guard_test.go` holds
  their length and their share of each package, but can't tell a fact from narration: a reviewer
  does.
- **Nothing personal, ever**, in code, tests, fixtures, docs or commit messages: no real account
  emails or labels, tokens, token file paths or machine names. Use placeholders such as `work`,
  `personal` and `test-token-work`. The repo is public, and its history with it.
- **Never log a token.** Redact `Authorization` and anything token-shaped in logs, errors and test
  output (`internal/redact`).
- **Hands off the real install.** Working on the repo, never read, copy or write the real config,
  state directory, ledger, readings or tokens, and never run the real router, dashboard or
  `claude` to see what changed: use the capture harness below.

## Writing the docs

The README and `docs/` are written for people running Claude Code on more than one Claude
account. Every page follows these rules, and a reviewer checks them:

1. **One idea a sentence.** Fewer than 5% of a page's sentences run over 25 words.
2. **One topic a paragraph,** its point first, 3 to 5 sentences. No paragraph runs over 100 words.
3. **Example first, rule after.** Show the command and what it prints, then explain.
4. **No fact-chains.** Three or more items make a list. Conditions make an if-then table.
5. **Name the thing.** At most one "its" a sentence, and only for the subject. Repeat the noun
   rather than leave a pronoun to work out.
6. **No possessive chains.** One possessive a noun phrase, and under 1.5 per 100 words on a page.
   A single possessive that reads naturally ("the router's choice") beats "the choice of the
   router"; a verb ("the router picks") beats both. Never drop the verb from a second clause.
7. **Plain words in their usual sense:** "if", not "where"; "only", not "alone"; "because" and
   "for example", not "as".
8. **One term, one meaning.** Each term is defined once, in `docs/glossary.md`, and never used for
   anything else.
9. **Headings that inform,** the first two words carrying it. H3 at most.
10. **The main path on the page.** Edge cases go one level down, in Reference or Troubleshooting,
    behind a clear link.
11. **Link to whole pages.** Never link to a heading in another file: the GitHub phone app opens
    such a link at the top of the page.
12. **Benefits first, and specific:** a number or something you'll see, never praise.
13. **"You" and the active voice.** Give a condition before the instruction it governs.

A feature page runs 300 to 700 words, with headings no deeper than H2, in this order:

- **Title:** the benefit in your words, for example "Pools: ring-fence client work to its own
  accounts".
- **Opening:** 40 to 60 words on what it does for you and when you'd want it.
- **The moment:** one still or clip, with a one-line caption, once one exists in `art/`.
- **Try it:** two to four commands, before any rule. Each comment goes on its own line above its
  command, and no line runs past 52 columns, a phone's width.
- **What happens:** 3 to 6 one-sentence bullets on what you'll notice.
- **Good to know:** 2 to 4 bullets of limits, costs and objections.
- **Reference:** a table of 8 rows at most, or links to the command, configuration and
  troubleshooting pages.
- **Related:** 2 or 3 links to other pages.

## Test isolation

No test touches the real network, environment, home directory, config, state, binaries or
notifications. Ever.

- **Inject** what a test needs: fake upstreams with `net/http/httptest`, and runners, clocks,
  probers, a `getenv`, a home directory, a state directory with its token files, switchboard's
  bin directory, Claude Code's config directory and a `PATH`, of its own. Write files under
  `t.TempDir()`; set variables with `t.Setenv`.
- **Every package with tests** runs them through `internal/testguard`, in a `TestMain` of that one
  statement: `func TestMain(m *testing.M) { os.Exit(testguard.Main(m)) }`. It gives the tests a
  throwaway home, clears the `SWITCHBOARD_`, `CLAUDE_`, `ANTHROPIC_`, `TMUX`, `ZMX_` and proxy
  variables, puts only stubs of `claude`, `osascript`, `launchctl`, `tmux` and `open` on `PATH`, and
  lets transports dial loopback alone. It fails the run, even when every test passed, where a stub
  ran, a dial was blocked, or anything real of switchboard's or Claude Code's changed.
- **testguard's own tests read the module's source** and fail on: a package with tests but without
  that `TestMain`; a change to the environment outside `testguard`; a process started outside its
  allow-list; an `http.Transport` not cloned from `http.DefaultTransport`; `os/user`; or the
  environment read as a package initialises.
- **`scripts/test-isolated` is the test gate:** every test, inside a macOS sandbox
  (`scripts/isolation.sb`) that denies the network beyond loopback, the router's port 4747, writes
  into the home and the real install, and running the real programs. Each run first proves the
  sandbox holds (`--self-check` does only that). Without `sandbox-exec` on macOS, the tests don't
  run.
- **The race detector is on for every package but `capture`,** unless `--quick` turns it off (see
  Gates). capture's tests draw every fixture at every size: under the detector they cost about nine
  times as much, and what they draw, the watch model, keeps the detector in its own tests.
- **The full lists** of what each guard watches and denies are in `internal/testguard` and
  `scripts/`: read them before changing either.
- **Known false failures:** testguard fails a run whose tests all passed where a real startup file
  (`~/.zshrc`, `~/.bash_profile`, `~/.bash_login`, `~/.profile` or fish's `config.fish`) changes
  during it, as when you edit your dotfiles mid-run, or where switchboard is upgraded mid-run, as
  by `brew upgrade`: what switchboard's `claude` link leads to changes, and the real router
  restarts on the new version and writes out the notifications' app and its sum again, or where
  Claude Code updates itself to a new version mid-run and moves `~/.local/bin/claude` on to it.
  If that's all it names and there's no `--- FAIL`, the run passed.
- **Never loosen a guard to make a test pass.** A test that needs what a guard blocks is a finding:
  inject it instead.

## The dashboard, by fixture

`cmd/capturetool`, a program of its own and never a switchboard command, draws a named fixture of
the real dashboard, built with every seam faked: it never dials the router, probes, or touches the
real install. `go run ./cmd/capturetool --fixture <name> --print --size 160x37` prints one as text
(`--ansi` with its colour, `--theme` in another theme); `--help` lists the fixtures.

- **The frames** in `testdata/vhs/reference/` are the tests' snapshots of what each fixture draws.
  capture's tests hold each fixture named after a frame to it, cell for cell, passing over nothing,
  and hold every view to its rows at every size; the dashboard package's tests hold its rules,
  never the frames.
- **A change that alters a screen on purpose** regenerates its frames in the same change, once the
  new drawing is right: `go run ./cmd/capturetool --frames testdata/vhs/reference [names…]`, every
  frame without names. A frame that changes when nothing meant it to is a regression to fix, not a
  frame to rewrite. Never edit a frame by hand.
- **The README's demos:** `--scenario` plays a scripted scenario in real time; their tapes are in
  `demo/` and their art in `art/`, as `demo/README.md` says.
- **Scaffolding:** the `vhs` tapes and captures in `testdata/vhs/` are for judging a milestone by
  eye, and are cleared once it's signed off.

## Releasing with mint

This repo releases with mint: `./release` runs `mint release` with the
flags you pass. Run `mint agent release` before releasing or suggesting a
release, and `mint agent` for mint's other guides.

The person releases this repo. When changes worth releasing have landed, say so and hand over
the release command. Release only when the person asks you to.

## The design record

The design record is kept with Ledger, in `.ledger/`.

- `ledger agent` prints how to keep it. The session-start hook prints where the record stands at each start and after each compaction, and sends Claude to `ledger agent` for the rest.
- Only `ledger add` writes the record. Never edit `.ledger/record.jsonl`.
