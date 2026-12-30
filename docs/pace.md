# Pace: long builds share the week, and none of it goes to waste

Pace keeps long builds from emptying your accounts early, or leaving part of a week unused. When
sessions use a pool too fast or too slowly, switchboard tells Claude in each long-running one what
to come to. You'd want it if you leave builds running for hours, several at once.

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
ease off     to 82% of what's being used

api-build   0.95 → 0.78  6 subagents
docs-build  0.73 → 0.60
web         0.40         too new to be told
notes       0.02         too small to be told
```

Here `api-build` used 0.95% of an account in the last hour. Claude in that session is asked to ease
to about 0.78%.

## What happens

- Switchboard works out the most the pool can take an hour and still last to every reset ahead.
- While use is more than 10% over or under that for half an hour, Claude in each long-running
  session gets one line of figures.
- Every session is asked for the same proportion, so no build has to stop for another.
- To ease off, Claude lets its running subagents finish and doesn't replace them all, or gives the
  next ones less to spend.
- With room to spare, and a computer that isn't already busy, Claude brings forward work you've
  already planned, and never makes work up.
- Your word wins: if you tell Claude to keep going at full speed, it does.

## Good to know

- **The line is advice.** The router never slows or stops a session, and a session can ignore the
  line.
- **It's quiet.** A session hears at most once an hour, and the hook costs no tokens while it says
  nothing. A session that's new or small hears nothing.
- **It covers the shared week only.** The 5-hour window and the week of a single model aren't part
  of pace. [Runway](dashboard/runway.md) shows those.
- **It can't reach a session between turns.** Claude hears as a turn starts or after a tool runs, so
  an idle session hears nothing.

To stop it, take switchboard's `UserPromptSubmit` and `PostToolUse` entries out of Claude Code's
settings. They stay out until you run `switchboard setup`. [The hooks](reference/hooks.md) says what
each entry looks like.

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
