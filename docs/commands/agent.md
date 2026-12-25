# `switchboard agent`: the guide Claude follows

`agent` prints the guide that tells Claude how to use switchboard: what the accounts and pools are,
and which command answers which question. It's for Claude, so you never need to run it yourself.

```console
$ switchboard agent
`claude` runs through switchboard, a local router that spreads Claude Code sessions across several
Claude subscriptions, which it calls accounts.
…
```

The skill that [`setup`](setup.md) installs has Claude run `agent` before any other switchboard
command.

- **The guide always matches the version you have installed,** because it's part of the program.
- **`agent` needs no config and no running router,** so Claude can read the guide even if
  switchboard isn't set up or the router is down.
- **`agent` takes no arguments,** and no flags of its own, only the ones every command takes. See
  [Commands](../commands.md).

## Related

- [Claude and switchboard](../claude-and-switchboard.md): what you can ask Claude, and what it runs.
- [`setup`](setup.md): installs the skill.
