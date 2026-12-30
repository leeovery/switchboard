# Theme files

A theme of your own is a file of colours in the themes folder. This page gives the format, every
token, and what the dashboard does with the background. To pick a theme, see
[Themes](../dashboard/themes.md).

```
# Lake: a dark theme.
canvas = #102030
text.primary = #ECEFF4
text.secondary = #CBD3E0
text.tertiary = #B0BBCC
text.muted = #93A1B5
text.subtle = #74849B
text.faint = #3D4F66
text.on-selection = #FFFFFF
text.on-attention = #F2D08A
accent.primary = #7CC4E8
accent.key = #8FB8F0
accent.mode = #7FD6C8
accent.attention = #F2C063
state.positive = #9BD08B
state.destructive = #F08A8F
bg.selection = #24405C
bg.attention = #33322F
bg.subtle = #182B3F
border = #35506B
```

## Where the file goes

Name the file `<slug>.theme`. A slug is lower-case letters, digits and hyphens, such as `lake`, and
doesn't start with a hyphen. Put it at the top level of `~/.config/switchboard/themes/`.

- Links are followed.
- The card reads the folder again each time it opens.
- If `$SWITCHBOARD_THEMES_DIR` or `$XDG_CONFIG_HOME` is set, the folder is elsewhere. See
  [Where the files are](files.md).

A file can't take the slug of a built-in theme. If a release adds a theme with the slug of your
file, the built-in one is used, and the card lists yours with `reserved name`. Rename the file to
get it back.

## The lines

- Each line is `key = #RRGGBB`, with no quotes.
- A line starting `#` is a comment.
- Each key appears once.
- A key switchboard doesn't know is passed over.

If a file doesn't load, the card says why beside its name:

| The card says | Then |
|---|---|
| `bad name` | The name isn't `<slug>.theme`. |
| `reserved name` | The slug is a built-in theme's. |
| `bad syntax` | A line isn't `key = value`, has a quoted value, or repeats a key. |
| `bad colour` | A value isn't `#` and six hex digits. |
| `missing tokens` | One of the 19 base tokens isn't there. |
| `unreadable` | The file can't be read. |
| `not found` | You picked the theme, and its file has gone. Another is drawn meanwhile. |

The log has the detail. While a theme you chose doesn't load, the dashboard draws in another:

| The theme is | Drawn meanwhile |
|---|---|
| the one you fixed | your pair |
| your pick for dark | `tokyo-night` |
| your pick for light | `tokyo-night-day` |

## Dark or light

The `canvas` decides which a theme is for. If it's darker than mid-grey, the theme is for a dark
terminal, and otherwise for a light one. The card lists it under Dark or Light to match.

A terminal is judged the same way, by the background it says it has. One that doesn't say is taken
for dark.

## The 19 base tokens

A token is named by what its colour means and how prominent it is, never by hue. A theme gives all
of these, or it doesn't load:

- `text.primary`, `text.secondary`, `text.tertiary`, `text.muted`, `text.subtle`, `text.faint`,
  `text.on-selection` and `text.on-attention`;
- `accent.primary`, `accent.key`, `accent.mode` and `accent.attention`;
- `state.positive` and `state.destructive`;
- `canvas`, `bg.selection`, `bg.attention` and `bg.subtle`;
- `border`.

## The chart tokens

The charts have tokens of their own. If a file leaves one out, the dashboard works it out from the
base tokens.

| Token | Colours |
|---|---|
| `viz.ramp.1` to `viz.ramp.4` | the fill of a bar, first cell to last; the first, a window that lasts to its reset, on Runway and Trends |
| `viz.track` | the track of a bar |
| `viz.pace` | the even-pace mark |
| `viz.reserve` | the mark for the cap, and the reserve on the cards on Trends |
| `viz.family.1` to `viz.family.4` | the model families: Opus, Sonnet, Fable and Haiku |
| `viz.version.1` to `viz.version.6` | the model versions: the newest in a family in the colour of that family, and an older one fainter |
| `viz.day.0` to `viz.day.4` | the shades of a day in YEAR, and of an hour in WHEN YOU WORK, from one with nothing on it to the busiest |
| `viz.account.1` to `viz.account.4` | the accounts in POOL on Trends, by place; a fifth on takes the colour four before it, fainter |

The colours are brought down to what the terminal shows.

A percentage is written in a colour of the bar. On a highlighted row, that colour or your red may be
hard to read. The dashboard then lightens or darkens it there, and nowhere else.

## The background, painted and put back

The dashboard paints the theme's `canvas` on every cell, and sets the terminal's own background to
match. It puts the background back when it stops: on `q`, an interrupt or a terminate signal, or a
crash it catches.

| If the terminal | It goes back to |
|---|---|
| reports as it turns light or dark | the background its profile sets |
| said a background that's the canvas of a built-in theme or of one you picked, as a crash leaves | the background its profile sets |
| said any other background | that background |
| didn't say | the background its profile sets |

The built-in `terminal` theme paints no background, so there's nothing to put back.

## Related

- [Themes](../dashboard/themes.md): the built-in themes, and how to pick them.
- [Where the files are](files.md): the themes folder, and the file that keeps your choice.
