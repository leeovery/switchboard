# `pace` JSON

`pace --json` prints how fast a pool is used, against the most it can take, and what each session
used. For what the figures mean, see [`switchboard pace`](../commands/pace.md).

```bash
switchboard pace --json | jq \
  '{used, recent, can_take, advice, scale}'
```

```json
{
  "used": 0.027,
  "recent": 0.031,
  "can_take": 0.0222,
  "advice": "ease",
  "scale": 0.822
}
```

Every use is a share of the largest account's week, an hour. So 0.027 is 2.70% of an account an hour.
Every worth is in US dollars, at API prices.

## The pool

| Field | Type | Meaning |
|---|---|---|
| `schema` | number | `1`. See [Reading the JSON](reading-the-json.md). |
| `pool` and `pool_label` | string | The pool shown. Left out if the config has no pools. |
| `from` and `to` | time | The span the use is over. Left out while `unknown` is `starting`. |
| `unknown` | string | Why the use isn't known: `starting` or `too little use`. Left out once it is. |
| `used` | number | What the pool used. Left out while `unknown` is there. |
| `recent` | number | What the pool used in the last 20 minutes, as a share an hour like `used`. Left out while `unknown` is there, and with `--since`. |
| `can_take` | number | The most the pool can take. `0` if no account has room. |
| `until` | time | When more next comes back. Left out if none does in the week ahead. |
| `advice` | string | `ease` or `room`. Left out while the pool is on pace or slowing, and with `--since`. |
| `scale` | number | What to multiply use by: `can_take` over `used`. Left out without `advice`. |
| `percent_worth` | number | What 1% of the largest account's week is worth. |
| `told` | boolean | `false` if the [config](../configuration.md) says to tell no session in the pool. Left out otherwise. |
| `sessions` | list of objects | Each session that used anything, biggest first. |

- **`unknown` is `starting`** just after the router starts, while it reads what was used before.
- **`unknown` is `too little use`** if the weeks rose too little in the last day to measure by.
- **`advice`** is how the pool stands now. Claude is told only once the pool has stood that way for
  half an hour.
- **`advice` is `ease`** if `used` is more than 5% over `can_take`, and `recent` is over `can_take`
  too. If only `used` is, the pool is slowing.
- **`advice` is `room`** if `used` is more than 10% under `can_take`.
- **`recent`** is missing too if the router started before switchboard could say it. Then `advice`
  goes by `used` only.
- **`scale`** is left out too if the pool used nothing.

## A session

| Field | Type | Meaning |
|---|---|---|
| `session` | string | The whole id of the session. |
| `name` | string | The [session name](../glossary.md). Left out if it has none. |
| `used` and `worth` | number | What it used, and what that was worth. |
| `come_to` | number | What it's asked to come to. Only with `advice`, on a long-running session that's asked. |
| `untold` | string | Why it's asked nothing: `new` or `small` whatever the pace, and `lighter` while the pool is used too fast. Left out on any other session, and with `--since`. |
| `main` | object | The part of the conversation itself, as `{used, worth}`. |
| `subagents` | list of objects | The part of each subagent, as `{id, used, worth}`, biggest first. |

- **`untold` is `lighter`** on a long-running session while the pool is used too fast but others use
  more.
- **`come_to`** is there with `told` `false` too, though the session doesn't hear it.

While `unknown` is there, each `used` is `0` and only `worth` counts.

With `--session`, `sessions` holds that session only, or nothing while `unknown` is `starting`. The
rest is still of the whole pool.
