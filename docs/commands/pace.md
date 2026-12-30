# `switchboard pace`: how fast the pool is used, and by which session

`pace` shows how fast your sessions use the shared week of a pool, against the most the pool can
take. Under that, it lists what each session used. For what Claude does with it, see
[Pace](../pace.md).

```console
$ switchboard pace
last hour

using        2.70% of an account an hour
can take     2.22%, until more comes back Sun 01:00
ease off     to 82% of what's used, biggest first

api-build   1.50 → 1.13  2 subagents
docs-build  0.73         others use more
web         0.45         too new to be told
notes       0.02         too small to be told
```

```bash
switchboard pace [--session <id>] \
  [--since <when>] [--pool <id>] \
  [--json | --pretty]
```

| Flag | Default | What it does |
|---|---|---|
| `--session <id>` | None | Shows one session, with its subagents. See below. |
| `--since <when>` | The last hour | Shows who used what since then. See below. |
| `--pool <id>` | The only pool, else the unfenced one | Shows that pool. |
| `--json` | Off a terminal | Prints JSON, even on a terminal. |
| `--pretty` | On a terminal | Prints the text, even off a terminal. |

`pace` needs the router. If the router isn't running, `pace` fails and says how to start it. If the
router started before `pace` existed, it says to restart the router. Once you have a second pool,
the heading names the pool, such as `pool Acme · last hour`.

## The pool

Every figure is a percent of one account's shared week. If your plans differ, that account is the
largest in the pool. How far too fast or too slow the pool is used is a percent of what it can take
an hour, never of a week.

| Line | What it says |
|---|---|
| `using` | What every session used in the last hour. |
| `can take` | The most the pool can use an hour and still last to every reset ahead, and when more comes back. |
| `can take  nothing until …` | No account has room, and when one next does. |
| `ease off  to 82% …` | The pool is used more than 5% too fast, and what the pool should come down to. |
| `slowing  1.30% an hour …` | The hour was more than 5% too fast, but the last 20 minutes weren't too fast at all. Nobody is asked to ease. |
| `room for  22% more` | The pool is used more than 10% too slowly, and how much more it can take. |
| `room for  3 times as much` | The same, for a pool that's nearly idle. It says no more than `over 10 times as much`. |
| `on pace` | Use is no more than 5% too fast, and no more than 10% too slow. |
| `telling  off …` | The [config](../configuration.md) says to tell no session in this pool. |

The time after `can take` is left out if no reset in the week ahead would raise the figure.

What the pool can take comes from the same forecast as the [margin](../glossary.md), so reserves,
limits and holds count. The two can still differ, because the margin goes by the last 24 hours and
`pace` by the last hour.

## The sessions

Each session that used anything is listed, biggest first. A session goes by its name, or by the
start of its id if it has none. The number is what the session used in the hour, in percent of an
account.

| Mark | Meaning |
|---|---|
| `1.50 → 1.13` | A long-running session, and what it's asked to come to. |
| `others use more` | A long-running session that isn't asked to ease. |
| `2 subagents` | How many of its subagents used anything in the hour. |
| `too new to be told` | It used too little in the hour before last to count as long-running. |
| `too small to be told` | It used less than 0.2% of an account in the last hour. |

There are no arrows while the pool is on pace or slowing. An arrow shows as soon as the pool is too
fast or too slow. Claude is told only once that has lasted half an hour. If the pool slows for even
a minute, the half hour starts again.

If the pool is used too fast, the biggest users are asked to ease first:

- What the new and small sessions used comes off what the pool can take.
- The long-running sessions share the rest. Those that use the most are cut to one level, and those
  under that level aren't asked.
- No session is asked for more than a quarter less at a time.
- A session whose cut would be under 3% isn't asked.

If the pool has room, every long-running session is told it can go up by the same proportion.

## One session: `--session`

```console
$ switchboard pace --session 0b5c6f2e
last hour

session      api-build
using        1.50% of an account an hour
ease off     to 1.13%

a51f03c2  0.80
b62a14d3  0.45
main      0.25
```

`main` is the conversation itself. Each other line is a subagent, by the start of the id Claude Code
gives it. A session that isn't asked says `others use more, so not asked` in place of `ease off`.
While the pool is slowing, it says `slowing  the pool, in the last 20 minutes`.

Name the session by its id, or by as much of it as is unique among the sessions that used
anything in the last two hours. Without `--pool`, `pace` finds the session in whatever pool it's in.

## Longer than an hour: `--since`

`--since` takes a day, a time today, or how long ago, such as `2026-10-01`, `14:00` or `2d`. It has
to reach back more than an hour.

- The figures are still an hour's use, averaged over the whole span.
- There are no arrows, because the advice goes by the last hour only.
- `can take` still says what the pool can take now.
- If the span starts before the first request of the pool, it counts from that request.
- If an account changed pools in the span, or was removed, percents go by what 1% is worth lately.

## When the use isn't known yet

Switchboard measures use by what requests would cost through the API. It turns that into percent by
how far the weeks of your accounts rose lately. Until it can, `using` says `not known yet`, and each
session shows its worth in dollars.

| It says | Why |
|---|---|
| `Too little was used in the last day to measure by.` | The weeks rose less than 3% of an account in the last day. |
| `The router started a moment ago, and is still reading what was used before.` | Run it again in a moment. |

## Examples

```bash
switchboard pace
# this session, from inside it
switchboard pace \
  --session "$CLAUDE_CODE_SESSION_ID"
# the biggest session since yesterday
switchboard pace --since 1d --json \
  | jq '.sessions[0]'
```

## Related

- [`switchboard status`: where every account stands](status.md): each window, and when it runs out.
- [`switchboard sessions`: what each session did, and what it cost](sessions.md): turns, accounts
  and worth.
- [`pace` JSON](../reference/pace-json.md): every field.
