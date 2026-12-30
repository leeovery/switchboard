# Themes: the dashboard turns light and dark with your terminal

Pick one theme for dark and one for light. The dashboard then changes from one to the other as your
terminal does, even while it's open. Nineteen themes are built in, and you can add your own. If you
want the same colours all day, fix one theme.

<div align="center">
<img src="../../art/themes.webp" alt="The themes card over the Overview, the dashboard redrawn in each theme the highlight reaches: rose-pine, nord-wave and nord, then the light catppuccin-latte, github-light, gitlab-light and gruvbox-light, then tokyo-night again" width="840">
</div>

*The themes card, and the dashboard redrawn in each theme you reach.*

## Try it

```bash
# Open the dashboard, then press t for the themes
switchboard dashboard
# Print your usage once, in the same themes
switchboard usage
```

`↑` and `↓` move through the card. Press `enter` to use a theme, then `esc` to close.

## What happens

- If you haven't picked a theme, the card opens by itself as you start the dashboard.
- Each theme you reach redraws the dashboard behind the card, before you pick anything.
- The card stays open when you press `enter`, so you can pick a dark one and a light one.
- If you leave one unpicked, you get `tokyo-night` for dark or `tokyo-night-day` for light, marked
  like a pick.
- On another device, the dashboard takes that device's mode as the window changes size, if its
  terminal answers when asked.

## What `enter` does

With no theme fixed:

| `enter` on | Does this | The card says |
|---|---|---|
| a theme you haven't picked | Picks it for dark or light, whichever its background is. | `use for dark`, `use for light` |
| one you've picked | Fixes it, so the dashboard stays in it. | `make fixed` |
| `terminal` | Fixes it, because it suits both. | `make fixed` |

With one fixed:

| `enter` on | Does this | The card says |
|---|---|---|
| the fixed theme | Unfixes it. | `dark only`, `light only`, `use the pair` |
| any other | Fixes that one instead. | `make fixed` |

Your [pair](../glossary.md) is your theme for dark and your theme for light. It's kept while another
is fixed. A theme you unfix takes its own place in the pair, and the other half stays as it was.
`terminal` has no place there, so unfixing it changes neither.

The choice is kept in `prefs.json`: see [Where the files are](../reference/files.md).

## What the marks mean

| Mark | The theme is |
|---|---|
| `● dark` | the one for a dark terminal |
| `● light` | the one for a light terminal |
| `● both` | the one for both, set in an older version |
| `● fixed` | the one the dashboard stays in, and the only mark |

## Dark themes

|  |  |
|:---:|:---:|
| <img src="../../art/theme-amber.webp" alt="The Overview in amber" width="420"><br>`amber`<br>Amber CRT | <img src="../../art/theme-catppuccin-mocha.webp" alt="The Overview in catppuccin-mocha" width="420"><br>`catppuccin-mocha`<br>Soft pastels, mauve first |
| <img src="../../art/theme-exchange.webp" alt="The Overview in exchange" width="420"><br>`exchange`<br>Telephone-exchange brass and walnut | <img src="../../art/theme-github-dark.webp" alt="The Overview in github-dark" width="420"><br>`github-dark`<br>GitHub's dark theme |
| <img src="../../art/theme-gitlab-dark-grey.webp" alt="The Overview in gitlab-dark-grey" width="420"><br>`gitlab-dark-grey`<br>Neutral greys, violet selection | <img src="../../art/theme-gruvbox-dark.webp" alt="The Overview in gruvbox-dark" width="420"><br>`gruvbox-dark`<br>Warm and earthy, yellow first |
| <img src="../../art/theme-horizon.webp" alt="The Overview in horizon" width="420"><br>`horizon`<br>Pink and peach on blue-grey | <img src="../../art/theme-nord.webp" alt="The Overview in nord" width="420"><br>`nord`<br>Cool blues on slate |
| <img src="../../art/theme-nord-wave.webp" alt="The Overview in nord-wave" width="420"><br>`nord-wave`<br>Nord on near-black | <img src="../../art/theme-rose-pine.webp" alt="The Overview in rose-pine" width="420"><br>`rose-pine`<br>Rose on deep violet |
| <img src="../../art/theme-tokyo-night.webp" alt="The Overview in tokyo-night" width="420"><br>`tokyo-night`<br>Blue and violet on near-black | |

## Light themes

|  |  |
|:---:|:---:|
| <img src="../../art/theme-catppuccin-latte.webp" alt="The Overview in catppuccin-latte" width="420"><br>`catppuccin-latte`<br>Mauve on pale grey | <img src="../../art/theme-github-light.webp" alt="The Overview in github-light" width="420"><br>`github-light`<br>GitHub's light theme |
| <img src="../../art/theme-gitlab-light.webp" alt="The Overview in gitlab-light" width="420"><br>`gitlab-light`<br>Violet on near-white | <img src="../../art/theme-gruvbox-light.webp" alt="The Overview in gruvbox-light" width="420"><br>`gruvbox-light`<br>Earthy colours on cream |
| <img src="../../art/theme-nord-light.webp" alt="The Overview in nord-light" width="420"><br>`nord-light`<br>Nord on pale blue-grey | <img src="../../art/theme-rose-pine-dawn.webp" alt="The Overview in rose-pine-dawn" width="420"><br>`rose-pine-dawn`<br>Pine on warm white |
| <img src="../../art/theme-tokyo-night-day.webp" alt="The Overview in tokyo-night-day" width="420"><br>`tokyo-night-day`<br>Tokyo Night, daytime | |

## `terminal`: your terminal's own colours

<div align="center">
<img src="../../art/theme-terminal.webp" alt="The Overview in terminal, in a Tokyo Night terminal" width="420">
</div>

`terminal` paints no background, and draws in the terminal's sixteen colours. Use it if your
background is transparent or an image.

## Themes of your own

Put a file named `lake.theme` in `~/.config/switchboard/themes/`, and the card lists `lake` when it
next opens. The file's `canvas` is its background, and says whether it's for dark or light.
[Theme files](../reference/theme-files.md) has a whole one to copy.

## Good to know

- **Following needs a terminal that reports the change.** Ghostty does, and tmux passes it on from
  version 3.6. Kitty from 0.50 doesn't while the dashboard paints its background, so restart the
  dashboard there.
- **The card doesn't open by itself** if you press a key, click or scroll first, or if the window is
  too small.
- **A theme set with `enter` in an older version is now fixed.** To follow the terminal, press
  `enter` on it. If you'd set only a dark or a light one, the card asks for the other.
- **The terminal's background decides.** It can stay dark while the Mac turns light.
- **`usage` and `setup` use the same themes.** If your fixed theme doesn't suit the terminal's
  background, `usage` prints in the pair's theme.
- **With `NO_COLOR` set,** the dashboard has no colour and `t` does nothing.

## Related

- [Theme files](../reference/theme-files.md): every token.
- [`switchboard usage`](../commands/usage.md): your windows, printed.
- [Running it](running-it.md): what the dashboard remembers.
