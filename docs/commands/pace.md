# `switchboard pace`: how fast the pool is used, and by which session

`pace` shows how fast your sessions use the shared week of a pool, against the most the pool can
take. Under that, it lists what each session used. For what Claude does with it, see
[Pace](../pace.md).

```console
$ switchboard pace
last hour

using        2.7% of an account an hour
can take     2.2%, until more comes back Sun 01:00
ease off     to 82% of what's being used

api-build   0.95 → 0.78  6 subagents
docs-build  0.73 → 0.60
web         0.40         too new to be told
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
largest in the pool.

| Line | What it says |
|---|---|
| `using` | What every session used in the last hour. |
| `can take` | The most the pool can use an hour and still last to every reset ahead, and when more comes back. |
| `can take  nothing until …` | No account has room, and when one next does. |
| `ease off  to 82% …` | The pool is used more than 10% too fast, and what to come down to. |
| `room for  22% more` | The pool is used more than 10% too slowly, and how much more it can take. |
| `room for  3 times as much` | The same, for a pool that's nearly idle. It says no more than `over 10 times as much`. |
| `on pace` | Use is within 10% of what the pool can take. |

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
| `0.95 → 0.78` | A long-running session, and what it's asked to come to. |
| `6 subagents` | How many of its subagents used anything in the hour. |
| `too new to be told` | It used too little in the hour before last to count as long-running. |
| `too small to be told` | It used less than 0.2% of an account in the last hour. |

There are no arrows while the pool is on pace. An arrow shows as soon as the pool leaves its pace.
Claude is told only once that has lasted half an hour.

## One session: `--session`

```console
$ switchboard pace --session 0b5c6f2e
last hour

session      api-build
using        0.95% of an account an hour
ease off     to 0.78%

a51f03c2  0.50
b62a14d3  0.30
main      0.15
```

`main` is the conversation itself. Each other line is a subagent, by the start of the id Claude Code
gives it. Name the session by its id, or by as much of it as is unique among the sessions that used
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
