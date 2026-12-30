# The hooks

`setup` adds three hooks to Claude Code's settings. They tell you when a session starts without
going through switchboard, and tell a long-running session how the pool's pace stands. For why a
session misses switchboard, see [Claude and switchboard](../claude-and-switchboard.md). For pace,
see [Pace](../pace.md).

| Hook | Runs | What it's for |
|---|---|---|
| `SessionStart` | As a session starts, resumes, is cleared or is compacted | Say that a session doesn't go through switchboard |
| `UserPromptSubmit` | As you send a prompt | Tell a long-running session how the pool's pace stands |
| `PostToolUse` | After each tool Claude runs | Tell a long-running session how the pool's pace stands |

```json
{
  "hooks": [
    {
      "type": "command",
      "command": "<the command below>",
      "timeout": 5
    }
  ]
}
```

All three run the same command, which is one line in the file. Here it's broken over lines, for
switchboard installed by Homebrew:

```bash
[ -x '/opt/homebrew/bin/switchboard' ] &&
  '/opt/homebrew/bin/switchboard' \
  hook claude-code || true
```

`switchboard hook claude-code` goes by the event that Claude Code names on its input.

## The entries

- Each entry is a group of its own under its event in `settings.json`, such as
  `hooks.SessionStart`, with no matcher.
- The path is the one `setup` ran from.
- Switchboard knows an entry by the shape of its command: the same path in both places, naming a
  binary called `switchboard`, then `hook`.
- If one event holds two of switchboard's entries, one is kept.

| If an entry | `setup` | The router, as it starts |
|---|---|---|
| Is right | Leaves it as it is | Leaves it as it is |
| Has another version's command, or another timeout | Puts it right | Puts it right |
| Sits under a matcher that doesn't run it every time | Puts it right | Puts it right |
| Names a different path | Puts it right | Keeps the path |
| Is new to this version | Adds it | Adds it, if another of the hooks is there |
| Was taken out by you | Puts it back | Leaves it out |

An empty matcher, `null` and `*` each run the hook every time.

## What's rewritten in settings.json

`setup`, `uninstall` and the router write the file only if an entry has to change. They lay out the
value of `hooks` afresh, two spaces a level, with your own hooks in it as they were and in their
order. Everything outside `hooks` stays as it was, byte for byte.

| If | Then |
|---|---|
| The file is a link, such as into your dotfiles | The file it leads to is written, and the link stays. |
| The file is read-only | The router leaves it, and logs that once a start. `setup` still writes it. |
| An event in `hooks` isn't an array | It's left alone, and the hooks of the other events are put right. |
| The file doesn't read as JSON, or `hooks` isn't an object | It's left alone. |

## To go without one

Take the entry out of `settings.json`, and it stays out through restarts and upgrades. Run
`switchboard setup` again to put it back. If you take out all three, the router adds none.

To stop only the lines about pace, set `tell` in the [config](../configuration.md) instead.

The router tells a hook you took out from a new one by `hooks.json`, in the
[state directory](files.md). It lists the hooks that switchboard has placed.

## What a session starting prints

Every `claude` that switchboard starts carries a mark, `SWITCHBOARD_STARTED`. The
`SessionStart` hook reads it.

| If the session | `switchboard hook claude-code` prints |
|---|---|
| Carries the mark | Nothing |
| Has no mark, and is starting or resumed | The notice below |
| Has no mark, and was cleared or compacted | Nothing, because it said so as it started |
| Sends input the hook can't read | Nothing |

```json
{"systemMessage": "<the notice>"}
```

The notice is one line. Here it's broken to fit:

```text
This session isn't going through switchboard, as
the claude that started it isn't switchboard's:
from a terminal, switchboard setup puts that right;
an app that runs its own Claude Code isn't routed.
```

Claude Code shows the notice to you. It adds nothing to what Claude is told.

## What the pace hooks print

`UserPromptSubmit` and `PostToolUse` ask the router whether the session has anything to hear. They
print nothing if it hasn't, so an ordinary tool call adds no tokens.

| If | `switchboard hook claude-code` prints |
|---|---|
| For a whole half hour, the last hour has been more than 5% too fast and the last 20 minutes too fast as well | The line below, once an hour while that lasts, to the biggest users |
| The last hour was too fast, but the last 20 minutes weren't | Nothing |
| The pool is too fast, but other sessions use more | Nothing |
| The pool has been more than 10% too slow for half an hour | The line, saying there's room, once until the pace has come back |
| The session isn't long-running, or didn't start through switchboard | Nothing |
| The config says to tell no session in the pool | Nothing |
| A subagent ran the tool | Nothing |
| The router doesn't answer within a quarter of a second | Nothing |

The router forgets who it told as it restarts. It then says nothing for half an hour, and after that
a session can hear again within an hour of the last time.

```json
{
  "hookSpecificOutput": {
    "hookEventName": "PostToolUse",
    "additionalContext": "<the line>"
  }
}
```

The line goes to Claude, and you don't see it in the session. Here it's broken to fit:

```text
Switchboard: the pool is being used at 2.70% of an
account an hour, and can take 2.22%. This session
used 1.50 in the last hour, the most of 2
long-running sessions: ease to about 1.13. Its
subagents used 0.45 to 0.80 each. For each one's
use: `switchboard pace --session 0b5c6f2e`. What to
do: `switchboard agent`.
```

If only one session is long-running, the line leaves out where it stands.

Each line told is an [event](events.md) too, so the Log shows it.
