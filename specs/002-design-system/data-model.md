# Data model: Design system and navigation

Nothing is stored in the database. The model is the theme tokens, the kinds of material and the sections.

## Theme tokens

Declared in `web/src/style.css`. The first value is for the light theme, the second for the dark one.

### Surfaces, text and actions

| Token | Light | Dark | For |
|---|---|---|---|
| `background` | `#ffffff` | `#16181c` | The page, dialogs, menus |
| `foreground` | `#14171f` | `#eceef2` | Text |
| `muted` | `#eef1f6` | `#22262d` | Flat panels, code |
| `muted-foreground` | `#4b5363` | `#b3bac6` | Secondary text |
| `border` | `#d5d9e0` | `#363b45` | Dividers |
| `input` | `#6b7280` | `#8b93a3` | The border of fields and of outline buttons |
| `primary` | `#1d4ed8` | `#8ab4ff` | Actions, links, what is selected |
| `primary-foreground` | `#ffffff` | `#0b1220` | Text on `primary` |
| `accent` | `#dbeafe` | `#1c3560` | Pale ground of what is active, counts |
| `accent-foreground` | `#1e40af` | `#cfe0ff` | Text on `accent` |
| `ring` | `#1d4ed8` | `#8ab4ff` | Focus |

### Statuses

Each has a colour for text and border and a pale ground. `destructive` is also the fill of the button that confirms a
loss, with `destructive-foreground` on it.

| Token | Light | Dark | Ground, light | Ground, dark |
|---|---|---|---|---|
| `destructive` | `#b91c1c` | `#f87171` | `#fef2f2` | `#331a1c` |
| `warning` | `#92400e` | `#fbbf24` | `#fffbeb` | `#2e2410` |
| `success` | `#166534` | `#4ade80` | `#f0fdf4` | `#12291b` |
| `info` | `#075985` | `#38bdf8` | `#f0f9ff` | `#10283a` |

`destructive-foreground` is `#ffffff` in the light and `#2a0a0a` in the dark theme. The grounds are named
`destructive-soft`, `warning-soft`, `success-soft` and `info-soft`.

### Kinds of material

| Kind | Fill, light | Fill, dark | Text on it, light | Text on it, dark | Line, light | Line, dark |
|---|---|---|---|---|---|---|
| `tab` | `#1f3fb8` | `#3f63e0` | `#ffffff` | `#ffffff` | `#1f3fb8` | `#8fa8ff` |
| `lesson` | `#6b2f8f` | `#8b4bb3` | `#ffffff` | `#ffffff` | `#6b2f8f` | `#cf9bf0` |
| `rig` | `#0f5740` | `#1a7356` | `#ffffff` | `#ffffff` | `#0f5740` | `#5cc7a0` |
| `track` | `#b8351a` | `#c4461f` | `#ffffff` | `#ffffff` | `#b8351a` | `#f59a7a` |
| `book` | `#f0be2c` | `#f0be2c` | `#14171f` | `#14171f` | `#8a6a00` | `#f0be2c` |
| `note` | `#dfe3ea` | `#3a404b` | `#14171f` | `#ffffff` | `#5b6472` | `#aab2bf` |

Names: `kind-tab`, `kind-tab-foreground`, `kind-tab-line`, and so on.

### Shapes and type

| Token | Value | For |
|---|---|---|
| `radius-lg` | 0.625rem | Panels, dialogs, blocks |
| `radius-md` | 0.375rem | Buttons, fields, badges |
| `font-sans` | Libre Franklin Variable, then the fonts of the device | All text but code |
| `bottom-bar` | 0, or 3rem or 4rem plus `env(safe-area-inset-bottom)` | The space that the bottom bar takes; 3rem when the window is lower than 480 px and at least 480 px wide, in px so that a large browser font does not make an upright phone low |

| Text | Size | Weight |
|---|---|---|
| Page title | 2rem, from `md` 2.5rem | 800 |
| Section title | 1.25rem | 800 |
| Sub-section title | 1rem | 600 |
| Body | 1rem | 400 |
| Label | 1rem | 600 |
| Secondary | 0.875rem | 400 |

Page and section titles have a letter spacing of -0.02em. The line height is 1.15 for a page title, 1.3 for a section
title and 1.4 for a sub-section title.

### Rules that tests hold

- Every token has two six-digit hex values.
- Text on its ground, 4.5:1 in both themes: `foreground`, `muted-foreground`, `primary` and each status on `background`
  and `muted`; `foreground` and each status on its pale ground; `foreground` and `primary` on `accent`; every
  `*-foreground` on its fill.
- The fills of any two kinds are at least 10 apart in OKLab times 100, in both themes.
- Lines and borders that carry a meaning, 3:1 on `background`: `input`, `ring` and the line of each kind.

## Section

A route is a section when its `meta.section` is set.

| Field | Meaning |
|---|---|
| `label` | The name in the bar: Songs, Library, Rigs, To sort |
| `icon` | The icon above or beside the name |

- The order is that of the routes.
- The route of the current page, or a parent of it, makes the section current. A page under `/settings` has none.
- A visitor sees no section. A user whose access ended sees none either, because no section would load for them.
- This feature sets it for the start page only: Songs.
