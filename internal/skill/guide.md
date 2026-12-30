`claude` runs through switchboard, a local router that spreads Claude Code sessions across several
Claude subscriptions, which it calls accounts.

Each account has a label, such as `Work`, which is what the user calls it, and an id switchboard
made from its subscription, such as `b6s7`. Name accounts to the user by their labels. Commands
take the id: `pin`, `--account` and `accounts edit`, `token` and `remove`. `switchboard status`
gives each account's `id` and `label`, and `sessions` and `history` a `label` beside each account's
id; `requests` and `events` give accounts by their ids alone, as the files keep them, and a line's
pool by its id with its `pool_label`. The accounts aren't numbered.

The accounts can be split into pools. A session started inside a pool's directories, or in a git
worktree of a repository inside them, is routed across that pool's accounts alone, and one started
outside every fence across the unfenced pool's.
A session started through switchboard has its pool's id in `$SWITCHBOARD_POOL`: pass
`--pool "$SWITCHBOARD_POOL"` to every `status`, `usage`, `pace`, `sessions`, `requests`,
`history`, `events` and `pin`, so you read and act on your own pool, named explicitly. It's empty
with a config without pools or in a session not started through switchboard, and `--pool ""` is no
flag.
`switchboard pool` lists the pools, their directories and accounts. A pool since removed, or another
Mac's brought in by `import`, keeps its history: `requests`, `history`, `sessions` and `events`
read it with `--pool` and its id.

- To find the account a session is on, run `switchboard status --session <id>`. Your own session's
  id is in `$CLAUDE_CODE_SESSION_ID`, and Claude Code's `/status` shows a session's id.

`status`, `usage`, `pace`, `sessions`, `requests`, `history` and `events` print JSON in your Bash
tool, as anywhere their output isn't a terminal, with no flag. `status --session <id>` alone
doesn't: it prints the account's label there too, for a statusline, and JSON, the account by its
id, only with `--json`. Just after an upgrade that made the account ids, the commands that read the
history may say it waits on its move onto them: `switchboard status` says what holds the move up,
and they work once it's done.

- To see every account's usage, run `switchboard status`. It prints the status document: each
  account's windows, with how much of each is used, as a fraction, and when it resets; each window's
  even pace, where even use would have put it by now, and its allowance, what can be spent of it an
  hour or a day and still last to its reset; what holds the account back, such as a limit it
  reached, a refusal, its reserve, `refused_read`, Anthropic refusing its usage read, which holds it
  back till a read comes back clean: `token_refused`, its token refused, lifted at once by a new
  token through `switchboard accounts token <id>`, or `subscription_ended`, its subscription ended,
  lifted once it's renewed, at the router's next clean read of it, within half an hour, or at once
  with `R` on the dashboard or `switchboard status --refresh`; or `token_foreign`, its token file
  holding another subscription's token, so it takes no requests till
  `switchboard accounts token <id>` gives it its own; how fast its 5-hour window, where it has one,
  as a verified Ultra account hasn't, has been used lately, and whether that has it under pressure,
  running out before it resets; and its sessions. With the accounts come `pool`, the room new
  sessions can go to, summed across the accounts; what's coming up, soonest first, as a limit
  lifting, a window running out or resetting, or a prime; the pool's pin, the account best used
  next, the router's health, and, where the config's `[export] dir` names a folder, how the router's
  hourly export of the history into it stands: when one last succeeded, why the last failed, in
  plain words, and when the one under way began, as one waiting on macOS asking the user to allow it
  waits. `demand` gives the pool's pace over the last 24 hours, its `day` in Pro weeks an hour, 10
  to an Ultra account and 5 to a Max one, so 0.32 is 3.2% of an Ultra account an hour. `margin`
  says whether the pool lasts the week ahead at that pace: `lasts` with `spare`, how much more it
  could be used and still last, or `runs_out`, when nothing has room left, with `less`, how much
  less use would last, left out if not even half would.
- After a limit is reset by hand on claude.ai, run `switchboard status --refresh`, which has the
  router first probe each account that can take no request, however lately it read it, but never
  twice in a minute, so it sees the reset.
- To see the sessions running and today's, run `switchboard sessions`: each one's account, model,
  what it's doing, its requests today and their `worth`, what they'd have cost through the API, in
  US dollars, and how it came to its account. `switchboard sessions <id>` gives one session, by
  as much of its id as is unique among today's, or a session of an earlier day by its whole id:
  each account it ran on, its moves, its turns, newest first, and its totals.
- To look back, with or without the router, run `switchboard requests`, through the request ledger,
  a JSON object a line for each of today's requests: its session, model and account, why it went
  there, its status, and the usage the API gave, `--session <id>` and `--account <id>` narrowing it;
  `switchboard history`, through the ledger and the readings history, the last 30 days, each
  account's requests by model, with their usage, sessions and `worth`, `unpriced` naming what that
  leaves out, and its moves, the limits it reached and its windows' highest use, then over those
  days each account's totals, its plan and its worth against it, each week's peaks, each week's
  tokens by who asked, as subagents, conversations, side requests or compactions, and what their
  worth went on, as cache reads or output, and over the last seven whole weeks, or those of the days
  `--since` gives, starting after the last week an account since removed, or moved to another pool,
  worked in, whether there are as many accounts as the use needs, or with `--windows`, each window's
  readings; or
  `switchboard events`, the router's events, a JSON object a line: sessions started and moved,
  limits, caps, refusals, holds, primes, pins, and the paces sessions were told. `--since` reaches
  back to a day, a time today or a while ago: `2026-10-01`, `14:00`, `2d`.
- To see how fast the pool is used against the most it can take, run `switchboard pace`: its use
  over the last hour, `used`, over the last 20 minutes, `recent`, and what it `can_take`, each a
  share of its largest account an hour, and every session that used anything. While the hour is more
  than 5% over what the pool can take, and the last 20 minutes are over it too, `advice` is `ease`;
  while the hour is more than 10% under, `room`. Each long-running session asked then has `come_to`,
  where to head, not a limit; one not asked to ease, as others use more, is `untold` as `lighter`.
  On pace, or while the hour is over but the last 20 minutes aren't, none is there. `told` is
  `false` where the config has sessions told nothing.
  `--session <id>` splits one session by subagent, and `--since` shows who used what over longer.
  See Pace, below.
- `switchboard usage` is the user's printout of every account's windows, and `switchboard dashboard`
  their live dashboard, of one pool: the pool the verbs act on, or with `--pool <id>` that pool,
  `P` turning to the next. Point the user to them when they want to look, rather than running them;
  read `status` yourself, as it gives what they show.
- To steer sessions, run `switchboard pin <id>`, which sends new sessions to that account, or
  `switchboard pin <id> <id>...`, which sends them to the best of those accounts until
  every one of them is out, and only then to the others. A pin is its pool's: the accounts given
  must be of one pool, and it steers that pool's sessions alone. Add `--move` to move running
  sessions there too, or `--session <id>` to pin that one session alone to one account. Add
  `--force` to clear the own pins of the pool's sessions as well, so `--move --force` puts every
  session of the pool on those accounts. `switchboard pin auto` goes back to routing, and
  `pin auto --force` clears the own pins of the pool's sessions too.
- To read the router's log, which says why each request went to its account, run
  `switchboard logs`.

Pace: the sessions of a pool share its accounts' weeks, and the aim is to use every week in full by
its reset, with never a time when nothing has room. While the pool is used too fast or too slowly, a
hook gives a long-running session a line that starts `Switchboard: the pool is being used at`, at
most once an hour. It says what this session used, and what to come to. Too fast, the biggest users
are asked first, for a quarter less at most each time; on pace, using more than the others is fine.

- To ease off, let the subagents that are running finish and don't replace them all, or make the
  next ones cheaper, with a smaller model or lower effort. Never stop work halfway.
- With room for more, bring forward work already planned. Never invent work to fill it.
- The line knows the pool, not this computer. Before starting more work, check the computer has the
  processor and memory to spare, and if it's already busy, carry on as you are.
- Where the user has said otherwise in this session, the user's word wins.
- Run `switchboard pace` unasked at two moments: to choose what to cut, as `--session` with your own
  id shows which subagent is heavy, and before starting a batch of subagents, to see there's room
  for it.

`status` and `pace` can differ: `demand` and `margin` go by the last 24 hours, and `pace` by the
last hour, so a burst shows in `pace` first. Pace is of the shared week alone: watch the 5-hour
window and a model's own week in `status`.

A move to another account costs one slower turn while the cache rebuilds there. A Claude Opus 5.6,
Claude Sonnet 5.6, Claude Sonnet 5.5, Claude Fable 5.2 or Claude Haiku 5.5 session that moves also
carries on without its earlier reasoning, though just after a compaction little or none of it is
left to lose. Switchboard counts a model it doesn't know yet as one of them.

Artifacts and uploads always live on the primary account of the session's pool, whichever account
the conversation is on.

For the rest, run `switchboard --help`, or a command's `--help`.
