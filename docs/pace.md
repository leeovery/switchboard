# Pace: long builds share the week, and none of it goes to waste

Pace keeps long builds from emptying your accounts early, or leaving part of a week unused. When
sessions use a pool too fast, switchboard asks the biggest users to let some go first. When there's
room, it says so. You'd want it if you leave builds running for hours, several at once.

## Try it

```bash
# See how fast the pool is used, against
# the most it can take
switchboard pace
# See which subagent of a session is heavy
switchboard pace --session 0b5c6f2e
# See who used what since yesterday
switchboard pace --since 1d
```

```console
$ switchboard pace
last hour

using        2.7% of an account an hour
can take     2.2%, until more comes back Sun 01:00
ease off     to 82% of what's used, biggest first

api-build   1.50 → 1.13  2 subagents
docs-build  0.73         others use more
web         0.45         too new to be told
notes       0.02         too small to be told
```

Here `api-build` used 1.50% of an account in the last hour. Claude in that session is asked to ease
to about 1.13%. `docs-build` uses less, so it carries on as it is.

## What happens

- Switchboard works out the most the pool can take an hour and still last to every reset ahead.
- While use is near that speed, a session can use far more than the others, and hears nothing.
- If use stays more than 5% too fast for half an hour, the biggest long-running sessions are asked
  to ease first, by a quarter at most each time. If the last 20 minutes are no longer too fast, the
  pool is slowing by itself, and nobody is asked.
- If use stays more than 10% too slow for half an hour, every long-running session is told how far
  up it can go.
- To ease off, Claude lets its running subagents finish and doesn't replace them all, or gives the
  next ones less to spend.
- With room to spare, and a computer that isn't already busy, Claude brings forward work you've
  already planned, and never makes work up.
- Your word wins: if you tell Claude to keep going at full speed, it does.

## Turn it off

```toml
[pace]
# no session is told of its pool's pace
tell = false

[[pool]]
id        = "q7mt"
label     = "Acme"
dirs      = ["~/Code/acme"]
# but sessions in this pool are
tell_pace = true
```

`tell` covers every pool, and `tell_pace` wins over it for one pool, on or off. The router takes up
a change within about 3 seconds. `switchboard pace` still shows the figures, and says that no
session is told. Both keys are in [Configuration](configuration.md).

## Good to know

- **The 5% and 10% are of the hourly speed, never of a week's use.** If the pool can take 2.0% of an
  account an hour, 5% too fast is 2.1% an hour.
- **Pace isn't the even pace.** The white mark on the dashboard shows where steady use would be by
  now. Pace is the most the pool can use and still last to each reset. If an account's week is about
  to come back, pace can run ahead of even.
- **The line is quiet, and only advice.** A session hears at most once an hour, as a turn starts or
  after a tool runs, and can ignore it. The router never slows or stops a session, and the hook
  costs no tokens while it says nothing.
- **It covers the shared week only.** The 5-hour window and the week of a single model aren't part
  of pace. [Runway](dashboard/runway.md) shows those.

## Reference

| Command | What it does |
|---|---|
| `switchboard pace` | Shows the last hour: what the pool uses, what it can take, and each session. |
| `switchboard pace --session <id>` | Shows one session, split between Claude and each subagent. |
| `switchboard pace --since <when>` | Shows who used what over longer than an hour. |

Every flag is in [`switchboard pace`](commands/pace.md), and every JSON field is in
[`pace` JSON](reference/pace-json.md).

## Related

- [Claude and switchboard](claude-and-switchboard.md): what else Claude reads, and what you can ask.
- [Limits and routing](limits-and-routing.md): what happens when an account runs out.
- [Glossary](glossary.md): what pace, long-running session and the other terms mean.
