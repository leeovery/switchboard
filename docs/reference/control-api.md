# The control API

The commands and the dashboard talk to the router over `control.sock` in the state directory. Only
its owner can read the socket. Every endpoint below answers in JSON. The verbs are the stable way
in: this page is for anyone who'd ask the router directly.

```bash
cd ~/.local/state/switchboard
curl -s --unix-socket control.sock \
  http://router/health \
  | jq '{ok, version, reports_pools}'
```

```json
{
  "ok": true,
  "version": "0.8.0",
  "reports_pools": true
}
```

## The endpoints

| Endpoint | What it does |
|---|---|
| `GET /health` | Says the router is alive, whether it's healthy, and the pools it routes for. |
| `GET /status` | The [status document](status-json.md) of a pool. |
| `GET /sessions` | The sessions routed in a pool in the last hour. |
| `GET /sessions/{id}` | Where one session sends its requests, as [`status --session` JSON](status-session-json.md). |
| `POST /sessions/{id}/pin` | Pins a session to an account, given as `{"account": "b6s7"}`. |
| `DELETE /sessions/{id}/pin` | Clears a session's own pin. |
| `POST /pin` | Pins a pool, given as `{"accounts": ["b6s7"], "move": false, "force": false}`. |
| `DELETE /pin` | Clears a pool's pin. |
| `POST /refresh` | Probes the accounts whose usage is older than `{"max_age": "30m"}`. |
| `GET /history` | Each account's use of a window over its current length, for the charts. |
| `GET /pace` | How fast a pool is used, against the most it can take, and what each session used. `used` is over the last hour, and `recent` over the last 20 minutes, as a share an hour. |
| `POST /pace/told?session=<id>&until=<ms>` | What a session is to be told of the pace now, or a 204 if nothing. |
| `GET /stream` | Each routed request as it happens, a JSON object a line, kept open. |
| `POST /restart` | Restarts the router now, without waiting for a quiet moment. |
| `GET /import` and `POST /import` | Whether an import is running, and taking in a staged import. |

- **The pin endpoints** answer with what they leave: a session, or the status document of the pool.
- **`POST /refresh`** also probes the accounts that can take no request anyway. It answers with the
  status document. With `"spaced": true`, it leaves out an account whose last read Anthropic
  refused, until that account's backoff ends.
- **`POST /pace/told`** counts what it answers as told, so asking takes the session's turn. `until`
  is when you stop waiting for the answer, in Unix milliseconds. Without one still to come, the
  answer is always a 204, and nothing counts as told. A session asked nothing gets a 204 too: one
  that others use more than while the pool is too fast, or any in a pool the config tells nothing.
  So does any session while the pool is slowing.
- **`GET /stream`** names the `pool` of each request, by id, if the config has pools.
- **`POST /restart`** refuses with a 409, saying why, if the router can't restart.

The router can't restart in these cases:

- it was run by hand;
- the config isn't valid, by the rules of the new version after an upgrade;
- its binary isn't there, or refuses to start;
- the config or the binary changed while the router checked them;
- the upgrade can't be copied in;
- an export is under way.

## `GET /health`

| Field | Type | Meaning |
|---|---|---|
| `ok` | boolean | `false` while the router fails too many of the requests it routes. |
| `reason` | string | Why it's unhealthy. |
| `listen` | string | The address the proxy listens on. |
| `version` | string | The version of the router. |
| `pid` | number | Its process id. |
| `started_at` | time | When it started. |
| `strips_own_headers` | boolean | `true` from a router that takes every `X-Switchboard-` header off before going upstream. |
| `reports_pools` | boolean | `true` from a router that reports the pools it routes for. |
| `pools` | list of objects | The pools the router routes for now, in the order of the config. |
| `moving` | object | How the moves of the record stand, as `moving` in the status document. |
| `restart` | object | The restart the router has due, as `restart` in the status document. Left out if none is. |

- **`listen`** may differ from the address the config names now. It's empty until the proxy
  listens.
- **`strips_own_headers`** decides whether `claude` sends the directory, the project, the pool and
  the name of the terminal session. See [What `claude` sets](environment.md).
- **A router from before pools** leaves `reports_pools` out. `claude` counts that router as down if
  the config has two pools or more.

Each entry in `pools` holds these:

| Field | Type | Meaning |
|---|---|---|
| `id` and `label` | string | The pool. |
| `dirs` | list of strings | Its folders, made absolute. Left out for the unfenced pool. |
| `written_dirs` | list of strings | Its folders as the config writes them. Left out for the unfenced pool. |
| `accounts` | list of strings | The ids of the accounts it routes in the pool. |
| `primary` | string | The primary among them. Left out if it has none. |

An account the config added after the router started waits for the next restart. Until then, it's
left out of `accounts`.

| If | `pools` is |
|---|---|
| The config has pools | Given |
| The config has no pools | Left out |
| The router routes nothing | Left out, with `ok` `false` and `reports_pools` set |

The router routes nothing if the config lost its pools and the accounts record can't say them.
That case is described in [The accounts record](accounts-record.md).

## Choosing a pool

`GET /status`, `GET /sessions`, `GET /history`, `GET /pace`, `GET /stream`, `POST /refresh` and
`DELETE /pin` each act for one pool:

| If | They act for |
|---|---|
| `?pool=<id>` names a pool | That pool |
| No pool is named | The pool the verbs act on |
| The config has no pools | Every account |
| The pool named isn't configured | Nothing: a 400 |
| No pool is named, and every pool is fenced | Nothing: a 400 |

The 400 answers `{error, pools, named}`. `error` says why in words. `pools` lists each pool you can
name, as `{id, label}`. `named` is the id named, if one was.

`POST /pin` acts in the pool of the accounts it names. `?pool=` needn't name it, but if it does, it
must be that pool.

## A session in a pool

A session resumed in another pool runs in both, and the work in each is its own.
`GET /sessions/{id}`, `POST /sessions/{id}/pin` and `DELETE /sessions/{id}/pin` take `?pool=` too.

| If | They answer or act for |
|---|---|
| `?pool=` names a pool | The session in that pool, or a 404 if it was never seen there |
| No pool is named, for `GET` or `DELETE` | The pool the session was routed in last |
| No pool is named, for `POST` | The pool of the account pinned to, if the session runs there |
| No pool is named, for `POST`, and the session doesn't run in that pool | The pool the session was routed in last |

In that last case, a pin to an account of another pool is refused.
