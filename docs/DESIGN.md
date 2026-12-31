# Design

This is the design guide of the web app in `web/`: how it looks, how it behaves and how a new page is made to match the
pages there are. It describes what the code does. Where this guide and the code disagree, one of them is a defect: fix
the code, or correct the guide in the same commit. It also has rules for what no page has yet: they say so where they
stand, and those for the coming features are in
[Rules for later features](#rules-for-later-features-no-page-uses-them-yet).

The app is Vue 3 with TypeScript, styled with Tailwind CSS 4 and its own class recipes in `web/src/components/ui/`.
It has no component kit. The icons are those of Lucide ([Icons](#icons)).
[ARCHITECTURE.md](ARCHITECTURE.md#the-web-app) says how the app is built and served, and
[DEVELOPMENT.md](DEVELOPMENT.md#end-to-end-tests) how its tests run.

## Principles

| Principle | What it means in the code |
|---|---|
| Neutral look, one accent | White or near-black surfaces and text, one blue for the primary action, links, the focus ring and what is on or selected, with a pale form of it behind what is active or marked. The status colours keep their usual meaning, and each kind of material has a colour of its own; neither is used for anything else. No shadows, no gradients. |
| Plain language | Short sentences in sentence case that say what happened and what to do next. See [Writing UI text](#writing-ui-text). |
| The server decides, the app shows | The app holds no business rule. It calls only the API of `api/openapi.yaml` through `web/src/api/client.ts`, shows the server's state, limits and reasons, and shows a refusal in the server's words. A table, limit or sentence of the server that the app repeats is pinned to its source by a test. |
| Usable at 360 px | Every screen works at a width of 360 px without scrolling sideways, and every control of a form is at least 44 px high. |
| Usable by keyboard | Every control is reached and used with the keyboard, the focus is always visible and never lost, and nothing needs dragging. |
| axe-clean in both themes | Every screen passes axe (WCAG 2.0, 2.1 and 2.2, levels A and AA, and best practice) in the light and the dark theme, and every pair of text and background has a contrast of at least 4.5:1. |

## Colour

### Themes

`web/src/style.css` declares each colour once, as `light-dark(<light>, <dark>)` in `@theme static`, from which Tailwind
makes the utilities (`bg-background`, `text-muted-foreground`). Each value is a six-digit hex value, so that
`web/src/themes.test.ts` can compute its contrast exactly. There are two themes, the light and the dark one.

| Token | Light | Dark | What it is for |
|---|---|---|---|
| `background` | `#ffffff` | `#16181c` | The page, dialogs, menus. |
| `foreground` | `#14171f` | `#eceef2` | All text. |
| `muted` | `#eef1f6` | `#22262d` | The ground under the pointer (the navigation, `outline` and `ghost` buttons), of an unavailable button and of a read-only field; once a page has them, also the button of a file field and a `neutral` badge. |
| `muted-foreground` | `#4b5363` | `#b3bac6` | Secondary text, such as a loading message and the text of an unavailable button. |
| `border` | `#d5d9e0` | `#363b45` | Every border and divider. |
| `input` | `#6b7280` | `#8b93a3` | The border of fields and of outline buttons. |
| `primary` | `#1d4ed8` | `#8ab4ff` | The blue: primary buttons, links, checkboxes and radios that are on. |
| `primary-foreground` | `#ffffff` | `#0b1220` | Text on `primary`. |
| `accent` | `#dbeafe` | `#1c3560` | The pale blue behind what is current (the section, the page of Settings, the file in the player) and an `accent` badge, such as the number at To sort. |
| `accent-foreground` | `#1e40af` | `#cfe0ff` | Text on `accent`. |
| `ring` | `#1d4ed8` | `#8ab4ff` | The focus outline of buttons, fields and links on the page. A link on a [filled block](#kinds-of-material) has its own. |

Each status has a colour for text and border and a pale ground. `destructive` is also the fill of the button that
confirms a loss, with `destructive-foreground` (`#ffffff`, dark `#2a0a0a`) on it. The grounds are those of the alerts.

| Token | Light | Dark | Ground (`…-soft`), light | Ground, dark |
|---|---|---|---|---|
| `destructive` | `#b91c1c` | `#f87171` | `#fef2f2` | `#331a1c` |
| `warning` | `#92400e` | `#fbbf24` | `#fffbeb` | `#2e2410` |
| `success` | `#166534` | `#4ade80` | `#f0fdf4` | `#12291b` |
| `info` | `#075985` | `#38bdf8` | `#f0f9ff` | `#10283a` |

Each kind of material has a fill (`kind-tab`), the text on it (`kind-tab-foreground`) and the line of a dashed outline
(`kind-tab-line`). The Library and Songs use the first two for the labels of their [rows](#a-search-and-its-results);
[Kinds of material](#kinds-of-material) says how else they are used.

| Kind | Fill, light | Fill, dark | Text on it, light | Text on it, dark | Line, light | Line, dark |
|---|---|---|---|---|---|---|
| `tab` | `#1f3fb8` | `#3f63e0` | `#ffffff` | `#ffffff` | `#1f3fb8` | `#8fa8ff` |
| `lesson` | `#6b2f8f` | `#8b4bb3` | `#ffffff` | `#ffffff` | `#6b2f8f` | `#cf9bf0` |
| `rig` | `#0f5740` | `#1a7356` | `#ffffff` | `#ffffff` | `#0f5740` | `#5cc7a0` |
| `track` | `#b8351a` | `#c4461f` | `#ffffff` | `#ffffff` | `#b8351a` | `#f59a7a` |
| `book` | `#f0be2c` | `#f0be2c` | `#14171f` | `#14171f` | `#8a6a00` | `#f0be2c` |
| `note` | `#dfe3ea` | `#3a404b` | `#14171f` | `#ffffff` | `#5b6472` | `#aab2bf` |

### Where each status colour is used

`alertVariants({ variant })` of `components/ui/alert.ts` gives the classes of a `<p>`, or of a `<div>` that holds a
message and a button; `role` is set where the message is one to announce. No page has a counter yet.

| Status | Form | Used for |
|---|---|---|
| Error | `alertVariants({ variant: 'destructive' })` with `role="alert"` | A failure of a form or an action; the failure of a load (`LoadFailure`) and the end of the login in front of the service (`AccessNotice`). |
| Error | `text-destructive` on a `<p>` | The message of a refused field, a counter over its limit. |
| Error | `buttonVariants({ variant: 'destructive' })` (see [Buttons](#buttons)) | The button that confirms a loss. |
| Warning | `alertVariants({ variant: 'warning' })` | A notice that something keeps a feature from working, or that something is missing. |
| Warning | `text-warning` | A counter near its limit (from 90 % of it), and the word "Missing" at a file or a result. |
| Success | `alertVariants({ variant: 'success' })` | The result of an action that stays on the page. |
| Info | `alertVariants({ variant: 'info' })`, the default | A note about the page that is no failure. |

A status is never a filled block: it is a pale box (`…-soft`) with a border and text in the colour of the status. Only
the button that confirms a loss is filled with red. The box is as wide as its place, holds a line of text or a text with
a button or a link beside it, which moves below where both do not fit, and breaks long words. A button in it is
`outline`.

### Rules

- Use the theme tokens through Tailwind classes (`bg-background`, `border-border`, `text-destructive`,
  `text-muted-foreground`). Never a palette colour of Tailwind (`text-red-700`, `bg-gray-100`) or a hex value in a
  component: the dark theme would not change it. The one exception is the white around a QR code
  ([Secrets shown once](#secrets-shown-once)).
- Do not dim text with opacity (`text-foreground/70`): dimmed text breaks the contrast rule. Secondary text is
  `muted-foreground`, a colour that keeps the contrast, and most of it is smaller (`text-sm`).
- `web/src/themes.test.ts` holds every pair of text and background in both themes at 4.5:1: `foreground`,
  `muted-foreground`, `primary` and each status on `background` and `muted`; `foreground` and each status on its pale
  ground; `foreground`, `muted-foreground` and `primary` on `accent`; each `…-foreground` on its fill. A new pair is
  added there first. It also holds `input`, `ring` and the line of each kind at 3:1 on `background`, and the fills of
  any two kinds apart from each other.
- A colour never carries meaning alone: an error also has words, a selected tab also has `aria-selected`, a current
  menu item also has `aria-current="page"`.

### Light, dark and the user's choice

With no choice stored, the CSS follows the device: `color-scheme` is `light dark`. The user can override it per device
in the menu of the top bar (`ThemePicker.vue`: System, Light, Dark). `composables/useTheme.ts` sets `data-theme` on
`<html>` (`tonesmith-light` or `tonesmith-dark`), which fixes `color-scheme`, and keeps the choice in local storage
under `tonesmith.theme`, the only thing the app keeps in local storage; System removes both. `web/public/theme.js`, a
classic script in the head of `web/index.html`, applies the stored choice before anything is painted: the app's own
script is a module, which runs after the browser has begun to paint, so that a slow load would show a light page to a
person who chose dark. It is a file, as the content security policy forbids inline script. `main.ts` hands the same
choice to the app before it mounts. `web/index.html` sets `theme-color` to `background` (`#ffffff` and `#16181c`) for
the browser's own frame.

## Typography

All text but code is Libre Franklin (`font-sans` of `web/src/style.css`), with the fonts of the device behind it. The
app serves the font itself, from `@fontsource-variable/libre-franklin`: the normal style only, one variable file for
each character set, of which a browser loads those that a page needs. `<code>`, `<pre>` and `font-mono` use Tailwind's
default mono stack (a tab in plain text is mono too, or its columns do not line up).

The text styles are below. A title class goes on the heading of whatever level the page needs (the pages
of the settings start one level lower), has no colour of its own and breaks a long word.

| Text | Classes | Size, weight and, for a title, line height |
|---|---|---|
| Page title | `title-page` | 2rem, from `md` 2.5rem; 800; 1.15 |
| Section title | `title-section` | 1.25rem; 800; 1.3 |
| Sub-section title | `title-sub` | 1rem; 600; 1.4 |
| Body | none | 1rem; 400 |
| Label, `<dt>`, the name of an entry, a fact that stands out | `font-semibold` | 1rem; 600 |
| Secondary | `text-sm text-muted-foreground` | 0.875rem; 400 |

Page and section titles also have a letter spacing of -0.02em. The product name in the top bar, the only `<h1>` of a
page, is `text-lg font-extrabold tracking-[-0.02em]`.

A state that stands in place of a page has a page title (`AccountDeleted`, and `EmptyState` at level 2). `EmptyState` at
level 3 has a section title, at level 4 a sub-section title.

Panels, dialogs and blocks have corners of `rounded-lg` (0.625rem), buttons, fields and badges of
`rounded-md` (0.375rem). The title of a dialog, in `ConfirmDialog` and `DetailDialog`, is a section title.

Long text must never widen the page: use `break-words` for names and titles, `break-all` for URLs, and `wrap-anywhere`
for keys and values. A name that is cut (`truncate`) gets a `title` with the whole of it. A `<p>` is the unit of text;
lists use `list-disc ps-6` or `list-decimal ps-6`.

## Spacing, layout and breakpoints

### The app shell

`App.vue` frames every page with `AppShell.vue`.

- **Top bar** (`TopBar.vue`): a `<header>` with `border-b border-border bg-background`, its row `mx-auto max-w-[96rem]
  px-4 py-2`. It holds the product name with `/icon.svg` (24 px, `alt=""`), linking to `/`, the navigation of the
  sections and one menu button (`ghost`). Signed in, the button shows the display name (cut when long) and is named
  "Account: …"; its panel (`rounded-lg border border-border bg-background`, no shadow) has the name (`font-semibold`),
  the email address, the link to [Settings](#settings), the theme, Sign out (not with a login in front of the service)
  and the version. Settings and Sign out are `outline`; the email address and the version are secondary text. Signed
  out, the button is Menu, with the theme and the version. The row is one line; only where less than 8 rem is left for
  the button, as with text at 200 % on a phone, does the button go to a line of its own.
- **Sections** (`SectionNav.vue`): one `<nav aria-label="Main">` with a list, for a signed-in user. A section is a route
  with `meta.section` (a label and an icon) in `router.ts`; one with several pages has them as children, and its link
  leads to the first. A link has its icon and its name, never cut. The current one, also on a page below it, has
  `aria-current="page"` and the mark of the Settings navigation. From `md` the links stand in the row of the top bar;
  below it they are a bar fixed to the bottom, with a line on top, in columns without a gap, equal where the names
  allow, the icon above the name (beside it in a window lower than 480 px and at least 480 px wide, the variant `short`,
  in px so that a large browser font does not make an upright phone low). The names stay whole in 360 px with text at
  200 %. There the focus outline is drawn inside the link. The number of what waits stands at To sort as a
  [badge](#lists-cards-and-tables), `plain` on the current section: after the name in the top bar, where it is the last
  section, and over the free place beside the icon in the bar, so that nothing moves when it comes. There is none when
  nothing waits. A screen reader hears "To sort, 3 waiting". `composables/useUnsorted.ts` asks for it after the sign-in
  and after each decision or deletion, never by the clock, and keeps the last number when that fails. `--bottom-bar` of
  `style.css` is the space the bar takes (0, 3 or 4 rem, plus the safe area), and `--bottom-space` that of the bar and
  the [player](#files-and-the-player) above it (the scroll padding adds 0.5 rem): use it for whatever stands at the
  bottom of the window.
- **Main area**: `<main class="mx-auto max-w-[96rem] px-4 pt-4">`, with `--bottom-space` plus 1 rem below. The page is at
  most 96 rem (1536 px) wide, and its content fills that width. What is read, not filled in, keeps short lines: a rule
  of `style.css` holds every `<p>` of `<main>` at 65 characters, except an alert (`alertVariants` lifts the limit) and
  those of a dialog.

### Settings

`pages/settings/SettingsLayout.vue` frames every page under `/settings`. Its `<h2>` is "Settings", the `<h2>` of all of
them (`title-page`), above a `<nav aria-label="Settings sections">`: links that wrap in a row on a phone and stand in a
column of `w-56` from `lg`. Each is a 44 px target with `rounded-md` corners, the focus outline of a button and, under
the pointer, a `muted` ground. The current one has `aria-current="page"` and the `accent` ground with
`accent-foreground` text, which keeps that ground under the pointer; what marks it without colour is `font-semibold` and
an underline (`decoration-2 underline-offset-4`). The section stands beside or below the navigation. Its title is an
`<h3 class="title-section">` that can take the focus, and its parts are `<h4 class="title-sub">` (the recovery codes,
one level below, `<h5 class="title-sub">`). A new section is a child route of `/settings` in `router.ts` with a
`settingsSection` label, which the navigation lists, and `/settings` opens the first, the account of whoever is signed
in. A route for administrators has `admin: true`: it is listed to them only, and whoever else opens its address is led
to the start page. A route of the built-in login has `builtInLogin: true`: it does not exist while a login in front of
the service replaces that.

### Page structure

A page is one `<section aria-labelledby="…-heading" class="flex flex-col gap-4">` that starts with its `<h2>` and an
optional introduction (`<p>`). Below come, in this order where they apply: the load failure, the alerts, the content,
the actions.

| Pattern | Classes |
|---|---|
| Page and section stack | `flex flex-col gap-4`; `gap-6` or `gap-8` between whole parts or forms of one page. |
| Forms side by side | `grid grid-cols-1 items-start gap-x-6 gap-y-8 lg:grid-cols-2`, as on the Account page. |
| Form | `<form class="flex flex-col gap-4" novalidate @submit.prevent="…">`. |
| Fields of a wide form | `<div class="@container"><div class="fields">…`: the fields stand below each other, and from `lg` in two columns where the container is at least 48 rem wide. A field takes the whole width; a short one that belongs beside another short one has `class="half"`. Both classes are in `style.css`. The order in the document stays the reading order. No page uses them yet. |
| Field | `flex flex-col gap-1` (label, hint, control, error, counter below them). |
| Row of buttons | `flex flex-wrap gap-2`; a single button in a `<div>` so it keeps its width. |
| Card or entry | `flex flex-col gap-2 rounded-lg border border-border p-4`. |
| Grid of cards | `grid grid-cols-1 items-start gap-3 lg:grid-cols-2`. |
| Description list | `<dl class="grid grid-cols-1 gap-x-4 gap-y-1 min-[20rem]:grid-cols-[max-content_minmax(0,1fr)]">`, `<dt class="font-semibold">`. A value (`<dd>`) has the size and the colour of text, in a card too. A value stands below its label where the window is narrower than 20 rem, as a phone is with large text. |
| Narrow block | `mx-auto max-w-md`: the empty state, and the sign-in and link pages. A list, a form or a section of any other page has no width of its own. |

The spacing scale is Tailwind's `1`, `2`, `3`, `4`, `6` and `8` (0.25 to 2 rem); 1 rem is the padding of every card
and of the shell.

### Breakpoints

Tailwind's defaults, but for `md`, which is 48 rem there: an unfolded phone held upright (755 px) has room for the
sections in the top bar. The app is built for the phone first and adds columns upwards.

| Breakpoint | Width | Used for |
|---|---|---|
| (none) | from 0 | One column; dialogs fill the screen. |
| `sm` | 40 rem (640 px) | A large dialog becomes a window; recovery codes stand in two columns. |
| `md` | 45 rem (720 px) | The sections move from the bar at the bottom into the top bar; two columns of the blocks of a [song](#the-page-of-a-song). |
| `lg` | 64 rem (1024 px) | Side columns; two columns of cards, of forms and of the fields of a form. |
| `xl` | 80 rem (1280 px) | Three columns of the blocks of a [song](#the-page-of-a-song). |

`short` is a variant of this app for a low and wide window, such as a phone held sideways (see
[The app shell](#the-app-shell)).

### The 360 px rule

At 360 px nothing scrolls sideways, except a table of columns or a tab inside its own box (see
[Lists, cards and tables](#lists-cards-and-tables)). What makes that hold: the shell's padding of 1 rem; `min-w-0` on
flex children that hold text; the breaking classes of [Typography](#typography); `flex-wrap` on every row of buttons;
menus at most `max-w-[calc(100vw-2rem)]` wide; blocks instead of tables where a list must fit a phone.

## Components

The shared components are in `web/src/components/`; those of one area go into a subfolder of it. Use one where it exists
rather than writing the markup again.

| Component | What it is for | Props, slots, events |
|---|---|---|
| `AppShell` | The frame of every page. Mounted by `App.vue` only. | Default slot: the page. |
| `TopBar` | Product name, the sections, and the account menu: whose account it is, Settings, the theme, Sign out and the version. | None. |
| `SectionNav` | The navigation of the sections ([The app shell](#the-app-shell)). In `TopBar` only. | None. |
| `AccessNotice` | Above every page: the login in front of the service (Cloudflare Access) ended or refuses the user; offers to reload. Mounted once in `App.vue`. | None. |
| `AccountDeleted` | In place of every page once a user of such a login deleted their account. Mounted once in `App.vue`. | None. |
| `ProviderLinks` | The identity providers as links that start a sign-in at one: a navigation of the browser, never a form post. | `providers`, `intent` (`signin`, `link` or `invite`), `action` (the words before the name); event `follow(slug, event)`. |
| `AccountExport`, `AccountDeletion` | The parts of the Account page that download the user's data and delete the account. | None. |
| `CodeStep` | The second step of a sign-in to an account with an authenticator app, on the sign-in and link pages. | `note` (what happened before); events `done`, `expired(reason, passwordOff)`. |
| `RecentSignInHint` | Says before a change that it needs a recent sign-in, and to a user who could not sign in again not to sign out for it. | `action`. |
| `security/AuthenticatorSection` | The part of the Security page for the authenticator app. | `authenticator`, `passwordSignIn`, `reload`. |
| `security/PasskeysSection` | The part of the Security page for the passkeys. | `passkeys`, `available`, `reload`. |
| `security/PasswordRemoval` | The part of the Security page that removes the password. | `removable`, `available`, `authenticator`, `passwordSignIn`, `reload`. |
| `security/RecoveryCodes` | Recovery codes that the server has just made: see [Secrets shown once](#secrets-shown-once). | `codes`, `passwordSignIn`; event `saved`. |
| `SignInAgain` | The answer to a change that was refused because the sign-in is too old: what to do, and for a user who could sign in again the button that signs out and returns. | `action`, `next`; event `signedOut`. |
| `ThemePicker` | The System, Light and Dark radios, a `<fieldset>` whose label rows are 44 px high. In the menu only. | None. |
| `ToastHost` | Shows the toasts of `useToasts()`. Mounted once in `App.vue`. | None. |
| `ConfirmDialog` | Asks before something is lost, or for consent. | `title`, `confirm` (button label), `cancel` (default "Cancel"), `consent`, `ready` (default true); `v-model:open`; event `confirm`; default slot: what is lost. |
| `EmptyState` | A place that has nothing yet: what will appear and how to start. | `title`, `description`, `level` (2, 3 or 4); slots `icon`, `action`. |
| `LoadFailure` | The content of a page or part could not be loaded; offers Try again. | `message`, `retry` (default true), `busy`, `told`; event `retry(button)`. |
| `LoadingMessage` | Says that something loads, until the page takes it away. | `text`. |
| `SearchField` | The field of a [search](#a-search-and-its-results) with its label, hint and refusal. With `composables/useSearchWords.ts`. | `hint`, `error`; `v-model`; event `typed`. |
| `ShowMore` | "Show more" below a list that comes page by page, and why the next page did not come. With `composables/useShowMore.ts`. | `more`, `busy`, `error`, `label`; event `show(button)`. |
| `DetailDialog` | The large dialog for one thing and what can be done to it. | `title`; `v-model:open`; default slot: the content. |
| `library/ResultRow` | One [result](#a-search-and-its-results) of the Library, an `<li>`. | `result`; default slot: what else a page says of it. |
| `songs/SongRow` | One song in a [list of songs](#the-start-page), an `<li>`, also on [the page of an entry](#the-page-of-an-entry), which does not know what the song has. | `song`. |
| `songs/SongBlock` | The frame of one thing on [the page of a song](#the-page-of-a-song), an `<li>`: the [filled block](#kinds-of-material) of its kind. In the two below. | `kind`; default slot: its title and facts; slot `status`: what stands below the block. |
| `songs/SongEntry` | An entry of the Library that a song has, with its note and "Detach". Only on a page that calls `provideFilePlayer`. | `entry`, `busy`, `failure`; events `note`, `detach(button)`. |
| `songs/SongLink` | A link that a song has, with "Change" and "Delete". | `link`, `busy`, `failure`; events `change`, `remove(button)`. |
| `songs/LinkForm` | The dialog that adds a link to a song or changes one. | `song` (its ID), `link` (none: adds one), `kind` (what a new one starts with); `v-model:open`; events `saved(song)`, `gone`. |
| `songs/CorrectSong` | The dialog that corrects title and artist of a song, and leads to the song that has the names already. | `song`; `v-model:open`; events `saved(song)`, `gone`. |
| `songs/AddFromLibrary` | The dialog that attaches an entry of the Library to a song, with a note. | `song` (its ID), `has` (the IDs of its entries); `v-model:open`; events `saved(song)`, `gone`. |
| `songs/AddToSong` | The dialog that attaches an entry of the Library to a song that is there or new, with a note ([The page of an entry](#the-page-of-an-entry)). | `entry`, `has` (the IDs of its songs); `v-model:open`; events `saved(entry)` (its ID), `gone`. |
| `songs/NoteField` | The field of a note, in the three dialogs that take one. | `hint`, `error`, `busy`; `v-model`; exposes `input`. |
| `songs/NoteForm` | The dialog with the note of an entry that a song has. | `song` (its ID), `entry`; `v-model:open`; events `saved(song)`, `gone`. |
| `songs/AddFile` | The dialog that [adds a file](#adding-a-file) to a song. Without a song it asks for title and artist and leads to the page of that song. | `libraries` (those that take files), `song` (its ID); `v-model:open`; events `saved(song)`, `stale` (the page may show no longer what there is). |
| `songs/NewSong` | The dialog that adds a song and leads to its page, or to that of the song that has this name already. | `words` (what the title starts with), `stays` (hands the song to its owner in place of leading there); `v-model:open`; event `added(song)`, with `stays` only. |
| `songs/SiteLinks` | The search sites of the user with the words filled in ([The start page](#the-start-page)). The page loads them with `composables/useSearchSites.ts`. | `sites`, `words`, `missing` (the kind that is looked for). |
| `library/KindLabel` | The name of a kind in its colour, of a result, an [entry](#the-page-of-an-entry) or what a song has. Both are in `library/kinds.ts`. | `kind`. |
| `library/BookCover` | The cover of a book on the page of its [entry](#the-page-of-an-entry), in room that it has from the start. | `id`. |
| `library/SharedBadge` | "Shared", in a neutral badge: every user sees this result, entry, folder or decision. | None. |
| `library/EntryFiles` | The files of an [entry](#the-page-of-an-entry) by folder, one folder open at a time. | `folders`, `libraries` (whether to name them), `labelledby`. |
| `library/FileRow` | One file of an entry, an `<li>`: its name as its control, its title where the name does not have it, its tuning and its size, whether it is in the player, and of a missing one since when and its last place. | `file`, `folder` (in its library), `place`. |
| `library/MissingFiles` | The warning at the top of an [entry](#the-page-of-an-entry) whose files are all missing. | `folders`, `libraries` (whether to name them); default slot: what can be done. |
| `library/UnreachableLibrary` | The line that says that a library cannot be reached, with the time of its last good reading, on the Library page and those of an entry and a song. | `library`. |
| `library/FileControls` | What can be done with a [file](#files-and-the-player): Play, Open or Download. Only on a page that calls `provideFilePlayer` (`composables/useFilePlayer.ts`). | `file`, `verb` (shows "Play" in place of the name), `on-block` (on a [filled block](#kinds-of-material)). |
| `library/MediaPlayer` | The [player](#files-and-the-player). One on a page, shown while `provideFilePlayer` has a file in it. | `file`, `next`; events `play(file)`, `close`. |
| `library/EntryForm` | The dialog with the form that adds a paper book, changes one that was added by hand, or [corrects](#the-page-of-an-entry) any other entry. The focus starts on the first field. | `entry` (none: adds a book), `reload`; `v-model:open`; event `gone` (the entry is no more, and with it what opened the dialog). |
| `library/WhatFilesSay` | Below a corrected field of that form: what the files say, with "Use this". | `said`, `busy`; event `use`. |
| `library/SortDialog` | The dialog that asks what a folder or a file is ([The list to sort](#the-list-to-sort)). | `place`, `reload`; `v-model:open`. |
| `library/FolderStanding` | What a folder or file counts as, on [the page of a folder](#the-page-of-a-folder), as the text of a paragraph. | `item`. |
| `library/SongPreview` | In that dialog, between the choices and the buttons: how many songs come of the folder, and a few of them, and the question whether the artists are one folder further down. | `place`, `choice` (none: it is empty); event `leave` (the user follows the link to the page of the folder). |
| `library/LossDialog` | The question before a decision about a folder or file loses [corrections](#the-list-to-sort), with `useLossQuestion`. | `v-model:open`; event `confirm`. |
| `library/EntryPicker` | The search for an entry: in that dialog for the book or course to join to, in `songs/AddFromLibrary` for anything. | `shared` (none: entries of every kind, own and shared), `except`, `has` (marked as in the song), `error`, `busy`; slots `fields` (below the search), `refusal` (below a result, with its `entry`); event `choose(entry)`; exposes `focus()`. |
| `library/EntryPlaces` | The folders of an [entry](#the-page-of-an-entry), with "Separate" and "Sort differently". | `entry`, `libraries` (whether to name them), `reload(id)`. |
| `library/PathName` | A path: the name `font-semibold`, the way to it before it in `muted-foreground`. | `path`. |
| `admin/UserDialog` | The dialog of one account: its facts and what an administrator can do with it. | `user`, `passwordSignIn`, `reload`; `v-model:open`. |
| `admin/ProviderDialog` | The dialog that adds an identity provider or changes one. | `provider`, `knownAddress`, `reload`; `v-model:open`; event `gone` (the provider is no more, and with it what opened the dialog). |
| `admin/ShareDialog` | The question before a library is shared with everyone: what that means, and a box to tick for the right to do so. | `name`, `isPrivate` (it was that of a user, so corrections go); `v-model:open`; event `confirm`. |
| `admin/LibraryDialog` | The dialog that connects a folder of the server, first the folder and then its name and who sees it, for a Calibre library the tag, too, or renames a library. | `library`, `users`, `reload`; `v-model:open`; event `gone` (the library is no more, and with it what opened the dialog). |
| `admin/FolderPicker` | The folders of the server, one level at a time, each to open or to choose; one that holds a Calibre library says so below its name. In `LibraryDialog` only. | Event `choose(folder)`; exposes `resume()`. |
| `admin/TagSelect` | The tags of a Calibre library, each with the number of its books, to choose one; with its own loading and failure, which also says that there is no tag. | `path`, `error`; `v-model`; exposes `focus()`. |
| `admin/RedirectAddress` | The address to register at an identity provider, with a button to copy it. | `url`, `describedBy`. |
| `admin/PasswordSignIn` | The switch of password sign-in under Instance settings: a button and a question, not a toggle, as turning it off locks people out. | None. |
| `admin/ShownOnceLink` | A one-time link the server has just issued, with a button to copy it. | `kind`, `label`, `url`, `expiresAt`, `dismissible`; event `dismiss`; default slot: the start of the sentence that says what it is for. |

The first comment of each component says more; read it before using one.

```vue
<ConfirmDialog
  v-model:open="deleting"
  title="Delete this note?"
  confirm="Delete this note"
  @confirm="remove"
>
  The note and its attachments are deleted.
</ConfirmDialog>

<LoadFailure v-if="loadError" :message="loadError" :busy="retrying" @retry="retry" />
<LoadingMessage v-else-if="!data" text="Loading the notes…" />
```

### Buttons

`buttonVariants({ variant, size })` of `components/ui/button.ts` gives the classes of a `<button type="button">` or a
`RouterLink`.

| `variant` | Used for |
|---|---|
| `default` | The one main action of a form or a place. At most one per form. |
| `outline` | Every other action, including one that starts a loss (Delete opens the question); its border is `input`. |
| `destructive` | Only the button that confirms a loss. |
| `ghost` | Cancel next to the primary or destructive action of a form, Done on a link shown once, the menu button of the top bar, a close button. |
| `link` | A button that looks like a link: blue and underlined. No page uses it yet. |

`size` is `default`, or `icon` for a button that holds only a sign and has an `aria-label`. Both are at least 44 px
high, and long text wraps. Hover underlines the text of a filled button and puts `muted` behind `outline` and `ghost`. A
button that is `disabled` or `aria-disabled` (`v-unavailable`) looks the same: `muted-foreground` on `muted`.

- A link that leads somewhere is a `RouterLink`, styled as a button when it is the action of a place. A button that does
  something is a `<button type="button">`, or `type="submit"` in a form.
- The order in a row is the primary action first, then the others, then Cancel. There are two exceptions: in
  `ConfirmDialog` Cancel comes first and the row is right-aligned; below recovery codes Copy and Download come before
  the primary "I have saved the codes".
- A button of a row in a list names its row for a screen reader: `aria-describedby` on the id of the row's title, or an
  `aria-label`.

### Links

- In text: a link is underlined and `primary`, with `text-primary underline underline-offset-4`. A link inside an alert
  has only `underline underline-offset-4`: it inherits the colour of the alert and is underlined.
- A link that stands on its own has the classes of a link in text, is a 44 px target and shows the focus outline of a
  button: `linkClass` of `components/ui/link.ts`.
- A link to another site has `target="_blank" rel="noopener noreferrer"`; where leaving the tab would lose text, its
  words say that it opens a new one.
- Links and other focusable elements that are neither buttons nor fields get the focus ring
  `focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring`.

### Forms

```vue
<form aria-labelledby="name-heading" class="flex flex-col gap-4" novalidate @submit.prevent="save">
  <h3 id="name-heading" class="title-sub">Name of the rig</h3>
  <p v-if="formError" role="alert" :class="alertVariants({ variant: 'destructive' })">
    {{ formError }}
  </p>
  <div class="flex flex-col gap-1">
    <label :for="ids.name" class="font-semibold"
      >Name<span aria-hidden="true" class="font-normal"> (required)</span></label
    >
    <p :id="ids.hint" data-hint class="text-sm text-muted-foreground">The name in your list.</p>
    <input
      :id="ids.name"
      v-model="name"
      type="text"
      required
      :class="inputClass"
      :aria-invalid="nameError ? 'true' : undefined"
      :aria-describedby="nameError ? `${ids.error} ${ids.hint}` : ids.hint"
    />
    <p v-if="nameError" :id="ids.error" class="text-destructive">{{ nameError }}</p>
  </div>
  <div><button v-unavailable="saving" type="submit" :class="buttonVariants()">Save name</button></div>
</form>
```

- **Labels**: every control has a visible `<label :for>` with `font-semibold`, ids from `useId()`. A group of controls
  is a `<fieldset>` with a `<legend>`, or a heading and `role="group"` with `aria-labelledby`.
- **Required**: the control has `required`, and the label ends with the mark above; a screen reader says it from the
  attribute. Fields without the mark are optional; there is no "(optional)".
- **Hints**: a `<p data-hint class="text-sm text-muted-foreground">` between the label and the control, referenced by
  `aria-describedby`.
- **Validation**: the server validates. Forms have `novalidate`, and the app checks nothing before it sends but what
  the contract states as a limit. A text over the limit is marked, not cut (no `maxlength`). The exception is
  [a file](#adding-a-file), whose refusal could come only after minutes: the app checks it and its form before it sends.
- **Errors**: a refused field gets `aria-invalid="true"`, and its message in `<p class="text-destructive">` below the
  control, first in its `aria-describedby`. The message is the server's, from `fieldErrors(problem)` of
  `api/problems.ts`. An error that is about no field is an `alertVariants({ variant: 'destructive' })` with
  `role="alert"` at the top of the form. After a refusal the focus goes to the first refused field.
- **Inputs**: the constants of `components/ui/field.ts`, each for the native element: `inputClass`, `textareaClass`,
  `selectClass`, `fileInputClass`, `checkboxClass` and `radioClass`. `autocomplete` names what the browser may fill,
  `off` otherwise.
- **Checkboxes** are for a choice that is saved with the form; the label wraps the box and its text:
  `<label class="flex min-h-11 items-center gap-2"><input type="checkbox" :class="checkboxClass" />…</label>`.
- **A choice that takes effect at once**, such as "I own a paper copy" in `pages/Entry.vue`, is such a checkbox too,
  outside a form. It has `v-unavailable` while its request runs, shows what the server has after the answer, and keeps
  the focus. A refusal is an alert above it. There is no toggle.
- **Radios**: in a `<fieldset>` with a `<legend>`, each with its text in a label, as in `ThemePicker`.
- **Selects**: a native `<select>`, with a first option that names "any" where nothing is chosen.

How the fields look:

- A text field, textarea, select and file input is at least 44 px high, as wide as its place, with text of 1rem (a phone
  zooms in on a smaller field), the border `input` and, with `aria-invalid="true"`, `destructive`. A placeholder is
  `muted-foreground`. A `readonly` text field or textarea stands on `muted`, and so does a select or a file input that
  is `disabled` while its form is sent.
- The browser draws the checkbox and the radio. They take `primary` as their `accent-color` and are smaller than 44 px,
  so the label around one is the target.
- The arrow of a select is ours (`select-arrow` in `style.css`), as far from the border as the text: that of the browser
  touches the border.
- The focus is the outline in `ring` that a button shows.

### Tabs

No page has tabs yet. The first ones follow the WAI-ARIA tabs pattern: a `role="tablist"` with an `aria-label`,
`<button role="tab">` with `aria-selected` and `aria-controls`, only the selected one in the Tab order, arrow keys, Home
and End to move, and `role="tabpanel"` with `tabindex="0"`. Lists that are pages of their own are a navigation of links
instead.

### Menus

A menu opens under its button, over the page, and is run by `composables/useMenu.ts`: Escape closes it and gives the
focus back to its button, and it closes when the focus leaves it (without moving the focus) and on a press outside. A
menu holds plain links and buttons in the order of Tab, not the `menu` role, and its button has `aria-expanded` and
`aria-controls`.

### Dialogs

All dialogs are a native `<dialog>` run by `composables/useModalDialog.ts`: `showModal()`, the page behind is inert, the
focus starts on the first control (or one the content focused), Tab wraps at the first and last control, Escape and a
click on the backdrop ask the owner to close it, the focus goes back to the control that opened it, and the toasts move
into the dialog while it is open. The owner decides with `v-model:open`; the content is rendered only while open.

`ConfirmDialog` asks before a loss: `role="alertdialog"`, Cancel first and focused, so Enter never loses anything; the
confirm button is `destructive`, or `default` with `consent`, and Cancel is `outline`. A question that has something to
tick or choose has it in its text, where the focus then starts; `ready` keeps the confirm button unavailable until it is
done, as in `admin/ShareDialog.vue`. Its box is at most 32 rem wide,
and a long text scrolls inside it. A dialog that shows or edits one thing fills the screen on a phone and is a large
window from `sm`, with a header that holds the title and Close (`ghost`, size `icon`), and a body that scrolls: that is
`DetailDialog`. What it holds has no more than the width it needs (`max-w-2xl` in the dialog of an account).

The `<dialog>` fills the viewport, dims the page with its `::backdrop` and centres the box (`data-dialog-box`), so that
a click beside the box lands on the dialog. The box is `bg-background` with a `border-border` border, `rounded-lg` and
no shadow; while `DetailDialog` fills the screen, it has neither corners nor borders at its sides. Dialogs open and
close without an animation. While one is open, a rule of `style.css` keeps the page behind from scrolling. The place of
the page's scrollbar is always kept (`scrollbar-gutter: stable`), so that nothing moves sideways.

A loss that the user confirms by typing, such as the deletion of their account (`AccountDeletion.vue`), is not asked
with `ConfirmDialog`, which closes with its answer: it is a form in a `DetailDialog`, so that a refusal shows at its
field. The focus starts on Close, so Enter loses nothing, and closing the dialog forgets what was typed.

A `DetailDialog` of one thing, such as `admin/UserDialog.vue`, shows its facts in a description list and then its
actions under a heading "Actions". An action that locks somebody out or cannot be undone asks first with a
`ConfirmDialog` that stands beside the dialog in the template, not inside it, so that Escape and the backdrop answer the
question only. A success is a toast; a refusal is an alert above the buttons, and a toast only when the dialog is gone
by then. An action that the server would refuse for this thing is not offered, and a sentence says why. After every
answer the list behind the dialog is loaded again, and the focus goes to the button that asked, or to the heading of the
actions.

### A link shown once

The server shows a one-time link only in the answer that issues it, so `admin/ShownOnceLink.vue` shows it at once: the
sentence says what it is for, until when it is valid and that it is not shown again, above a read-only field and Copy
link, with the outcome of copying in a `role="status"`. The focus stays on the button that asked, so a success toast
says that the link has appeared and where. The link lives in the memory of the component that asked for it, never in the
address or storage: it is gone when the dialog closes, when the page is left, or with Done. One that arrives after its
dialog was closed is not shown, and a toast says so.

### Secrets shown once

What the server shows only once and cannot be issued anew without a loss, such as recovery codes, takes the place of the
part that asked for it (`security/RecoveryCodes.vue`): its heading takes the focus, it can be copied and downloaded, and
it stays until the user says that it is saved. Leaving the page before that asks first with a `ConfirmDialog`, and
closing or reloading the tab asks as the browser does. Who has signed out is not held back. Such a secret lives in the
memory of the component, never in the address or storage, and one that arrives after the page was left is not shown: a
toast says so.

A QR code stands on white with white padding in both themes, as scanners need a quiet zone: the one place with a fixed
colour (`bg-white`). What it encodes is also shown as text to type.

### Toasts

`useToasts()` from any component: `toasts.success(message)`, `toasts.info(message)`, `toasts.error(message)`, with
`{ timeoutMs, link }` (a `timeoutMs` of 0 keeps it until dismissed). Success and info stay 5 s, errors 10 s; a toast
stays while the pointer or the focus is on it and gets its full time again after. Screen readers hear them through live
regions that hold the text only (polite for success and info, assertive for errors). Dismissing gives the focus back to
where it came from.

A toast looks like an alert: `alertVariants` with `success`, `info` or, for an error, `destructive`. Its dismiss button
is `buttonVariants({ variant: 'ghost', size: 'icon' })`, with `aria-label` and
`<span aria-hidden="true">&times;</span>`, and stays beside a long message. The message starts with its kind
("Success:", "Info:", "Error:"). The toasts stand one below the other in the bottom right corner, 1 rem from the right
edge and 1 rem above the bottom edge, the bar of the sections or the player, at most 24 rem wide, and appear without an
animation.

`link: { label, to }` puts a link to what the toast is about below the message, a 44 px target in the colour of the
toast. It is a shortcut: the toast goes, and the live region does not say the link, so the page has to lead there as
well. Nothing else is done from a toast, and nothing is undone in one.

Use a toast to confirm an action whose result is not otherwise announced, above all one after which the control is
gone or the page changes. Show a failure next to what failed, as an alert or a field error, not as a toast: the user has
to act on it there. The failure is a toast only when that place is gone by the time of the answer, such as a menu that
was closed, or when a link leads to [a file that is missing](#files-and-the-player).

### Lists, cards and tables

- **A list without bullets or numbers** has `role="list"`, or Safari does not take it for a list. One that shows them
  needs no role. `web/src/listRoles.test.ts` checks it.
- **Lists of things** are `<ul>` of blocks (the card of [Page structure](#page-structure)), each with its own heading or
  title, labelled by the page heading (`aria-labelledby`). A `<dl>` inside a block gives the facts.
- **A list to choose from**, such as the folders in `admin/FolderPicker.vue`, is a `<ul>` of rows
  (`flex flex-wrap items-center gap-2 border-b border-border py-2`): the name (`font-semibold wrap-anywhere`), and
  beside it, or below where both do not fit, its `outline` buttons.
- **A list that the user orders**, the search sites of `settings/SearchSites.vue`, is an `<ol role="list">` of cards in one
  column at every width. Each has the buttons "Move up" and "Move down", named `Move up: ${name}`; nothing is dragged.
  At either end of the list the one that leads no further is `v-unavailable`, so that it keeps the focus. A move is stored
  at once, the focus stays on the button of the thing that moved, and a `role="status"` says its new place.
- **Tables** only for data in columns. The table is inside a `<section>` with `aria-label="… table"`, `tabindex="0"`,
  `overflow-x-auto` and the focus ring classes: the only kind of box that may scroll sideways at 360 px, and one the
  keyboard can reach and scroll. Headers are `<th scope="col">`. The table is `w-full text-left text-sm`, its cells
  `px-3 py-2 align-middle`, its rows `border-b border-border`, its column heads `font-semibold text-muted-foreground`
  on one line, without stripes.
- **Badges** mark a state, a tag or a count: `badgeVariants({ variant })` of `components/ui/badge.ts`, `neutral`
  (default, on `muted`), `accent` (on `accent`) or `plain` (on `background`, for a place that has the `accent` ground
  itself). Several stand in a `<ul role="list" class="flex flex-wrap gap-1">`. A badge is not a control, so it is only
  as high as its text, and a long one wraps.
- **Dates** are `<time :datetime>` with `Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })`, and
  where the time is shown also `timeStyle: 'short'` (the security events: `'medium'`).

### A search and its results

`pages/Library.vue` is the pattern; `composables/useSearchWords.ts` keeps the words in the address. [The start
page](#the-start-page) follows it, too.

- **The form** is a `<form role="search">` with a labelled field of `type="search"` and, beside it from `md`, a native
  select "Kind" whose first option is "All kinds". There is no button: the search starts 300 ms after the typing stops,
  at once on Enter and with the choice of a kind. The focus stays where it is.
- **The address** has the words and the kind (`?q=&kind=`), and the page shows what its address says. Typing replaces
  the entry of the history, choosing a kind adds one.
- **Until the answer comes** the results of the search before stay, below the line that says what they are. An answer
  that a newer search has overtaken is dropped (`latestLoad`). A search that fails takes them away. Words
  that the server refuses are an error at the field, without a move of the focus; the line above the results says it too.
- **A library that cannot be reached** has a line in the `warning` box between the form and the results, one for each that
  the user sees: its name and the time of the last good reading (`library/UnreachableLibrary`). There is none when all is
  well.
- **A line above the results** says what is listed ("The first 50 books for “care”"). It is a `role="status"` that is
  always in the page and changes only with an answer. Where nothing is listed, an `EmptyState` says the same to the
  eye, names the kind and has a button back to all kinds, which gives the focus to the select. Only without words and kind
  is it about the Library as a whole: "No library yet" for a user who has neither a library nor a book, or that nothing
  was found yet. It offers to add a paper book then, and to an administrator without a library also to connect a folder.
- **"Add a paper book"** (`outline`) stands below the title, always, and opens `library/EntryForm`. Afterwards the
  dialog closes, the search on the page runs again, a toast says that the book is added, and the focus is on this button
  or, if that is still there, on the one that opened the dialog.
- **Results** are the rows of one bordered list (`rounded-lg border border-border`, each row with `border-b` and `p-4`),
  not blocks: hundreds of filled blocks cannot be read. A row has the name of the kind in a small filled label
  (`rounded-md px-2 py-0.5 text-sm font-semibold` in the colour of the kind), above the text or from `sm` in a column
  beside it, with the badge "Shared" (`library/SharedBadge`) beside or, in that column, below it for what every user
  sees, then the title (`font-semibold`) and the person. The title is the link to the [page of the
  entry](#the-page-of-an-entry), a 44 px target (`linkClass`); that of a file without an entry is text. Below them
  `text-sm` comes "Missing" (`text-warning`) for an entry whose files are all missing, but not for a book that its user
  added by hand or owns on paper, and why it matched, where that cannot be seen: the path of the file, which breaks and
  is never cut, or "Found in the description." In `muted-foreground` comes "Guessed from the name". Last, a result that
  is one file has its Play, Open or Download ([Files and the player](#files-and-the-player)). A search for other words
  does not stop what plays.
- **The colours of the label**: `book` for a book, `lesson` for a course, a video and a lesson, `tab` for a tab, `track`
  for a track, `note` for a document, a link and any other file.
- **More results** come with a button "Show more" (`outline`) below the list, never by scrolling. It keeps the focus;
  with the last results it goes, and the focus goes to the first new row (`tabindex="-1"`). A failure is an alert above
  the button, which is the other try. `ShowMore` with `composables/useShowMore.ts` does this, and
  `composables/pagedList.ts` the whole of a list that has no search.

### The start page

`pages/Songs.vue` shows the songs of the user. Its search has the form, the address, the line above the results and the
failures of [the search of the Library](#a-search-and-its-results), without a choice of kind.

- **Without words** it lists the songs that were opened last under "Opened last", which is not there before one was
  opened, and below them "All songs" by artist.
- **With words** it lists the songs that match under "Matching songs", and below them under "In the Library" the results
  that belong to none of these songs, in the rows of the Library. A result that has a song names it as a link, after
  "Song:". One without a song that is a tab, track, video or document has "Make it a song" (`outline`), which does what it
  does on [the page of an entry](#the-page-of-an-entry); its accessible name ends with the title, and a refusal is an alert
  above it. A part without anything is left out, and an `EmptyState` says when both are empty. When only the Library
  fails, the songs stay, and the failure stands below them.
- **A song** is a row of a bordered list, as a result is: its title (`font-semibold`), the link to its page, and below
  it the artist, or "No artist" in `muted-foreground`. Below them, or from `sm` in a column of their own, stand the kinds of
  what it has, as the labels of the Library.
- **"Not what you want?"** stands below the results of a search, also when there are none. It offers the search sites with
  what stands in the field filled in, also before the search for it has started, and below them "New song".
- **A search site** (`songs/SiteLinks`) is a link that looks like an `outline` button, with the sign `ExternalLink` and
  the name of the site. It opens a new tab with `rel="noopener noreferrer"`, and its `aria-label` says what is looked for:
  "Search Google for a backing track in a new tab". Without sites there is nothing in their place; when they cannot be
  loaded, a `LoadFailure` stands there, and the rest of the page works.
- **"New song"** (`outline`) stands above the lists while there are no words, and below the search sites with words, which
  the title in its dialog (`songs/NewSong`) then starts with. The page of the song follows, and a toast says whether it is
  new or was there already.
- **Each list has a "Show more" of its own** that names it: "Show more songs", "Show more from the Library".
- **"Add a file"** (`outline`) stands beside "New song" in both places, for a user with a library that takes files. It
  opens the dialog of [Adding a file](#adding-a-file), and the page of the song follows.
- **A user without any song** reads in an `EmptyState` "No songs yet" which place of a folder makes one, and is led to
  the Library. A sentence before that leads who has songs in another folder to To sort. "New song" stands above it.

### Kinds of material

- A kind is tab, lesson, rig, track, book or note. In a long list it is a label of a row ([A search and its
  results](#a-search-and-its-results), which also says which kind has which colour); the rules below are for the few
  things of a song. Its colour always stands with the name of the kind, and is used for nothing else. A status beside it
  is told apart by its form and its words, not by its colour.
- **What exists is a filled block** (`songs/SongBlock`): `flex flex-col gap-1 rounded-lg p-4` with
  `bg-kind-tab text-kind-tab-foreground` (for its kind), the name of the kind above (`text-sm font-semibold`) and the
  title below (`title-sub`). Where the block leads somewhere, its title is the link: 44 px high, underlined, in the text
  colour of the block, and so is its focus outline, as `ring` cannot be seen on a fill. That is `blockLinkClass` of
  `components/ui/link.ts`, in place of `linkClass`; `library/FileControls` takes it with `on-block`.
- **What is missing is a dashed outline**: `flex flex-col items-start gap-2 rounded-lg border-2 border-dashed p-4` with
  `border-kind-lesson-line` (the `-line` colour of the kind) and `text-foreground`. It holds the name of the kind
  (`text-sm font-semibold`), a sentence that says what is missing and, where the app can help, what to do about it, as
  `outline` buttons.
- **A status of a thing** is the pale box of an alert below its block (`flex min-w-0 flex-col gap-2` around both), never
  a fill of the block. What can be done with the thing stands there, too, as `outline` buttons.

### The page of a song

`pages/Song.vue` shows everything that a song has, and what it does not have, on one page.

- **Top**: the title of the song as the page title, the artist below it, or "No artist", in `muted-foreground`
  (`flex flex-col gap-1` around both). Below them stands the line of each library that has files of the song and
  [cannot be reached](#a-search-and-its-results). The page stacks its parts with `gap-8`.
- **"What you have"** has a [block](#kinds-of-material) for each thing, in
  `grid grid-cols-1 items-start gap-3 md:grid-cols-2 xl:grid-cols-3`, in the order of the server: first what is from the
  Library, then the links. Without any, the part is left out.
- **"Add a link"** (`outline`) stands below the artist, always, and in each outline of what is missing, there named "Add
  a link to a track". Both open `songs/LinkForm`, whose kind starts with what is missing there, else with the tab. The
  page shows the song that the server answers with.
- **"Add a file"** (`outline`) stands before it when the user has a library that takes files (`add_to`), and opens the
  dialog of [Adding a file](#adding-a-file). When the song has no artist, a sentence that it needs one first, and that
  "Correct" gives it one, stands below in place of the button. Without such a library there is neither.
- **"Add from the Library"** (`outline`) stands last in that row and opens `songs/AddFromLibrary`: the search of the
  Library over every kind, own and shared, then a field for a note, then what was found, each with the name of its file,
  as several files of a song have one title. "Add" attaches it with the note and closes the dialog. What the song has
  already says "Already in this song" in place of the button. A refusal stands below the result that was pressed.
- **A tab, track, video or document** (`songs/SongEntry`) has the name of its file as its title, which downloads, plays
  or opens it as [everywhere](#files-and-the-player), and below it `text-sm` the tuning, where it is known, and the note
  of the user ("Note: …"). Below the block of every entry stand "Add a note" or "Change note", which opens
  `songs/NoteForm`, and "Detach". The one in the player says "In the player" and keeps its colour. The player has no "Next"
  here.
- **What is no single file** has a title that leads to its page in the Library: a book and a course, with the author or
  teacher below; a file that is missing, with a `warning` box below the block that begins with "Missing"; and a file
  that is there more than once, with an `info` box that says so.
- **A link** (`songs/SongLink`) has its name as the title, after the sign `ExternalLink`, and the host of its address
  below it; without a name the host is the title. It opens a new tab with `rel="noopener noreferrer"`, and its
  `aria-label` says the name, the host and the new tab. Its kind is that which the user gave it, and Link for a page.
  Below its block stand "Change", which opens the same dialog, and "Delete", which asks first; a refusal to delete is an
  alert above them. An address that is neither `http` nor `https` is shown as text, never as a link.
- **"What is missing"** has a dashed outline for the tab, the track and the lesson that the song lacks, in the same grid.
  Each offers the search sites, as [the start page](#the-start-page) does, with artist and title and with what is missing
  filled in, and below them "Add a link". A thing whose file is missing stands in both parts. When nothing is missing,
  the part is left out.
- **Detaching asks nothing**, as nothing is lost. Above "What you have" a `success` box says what is detached and that it
  stays in the Library, with "Undo", which gets the focus and attaches it again with its note. The box is no toast and does
  not run out: it stays until the next change of the song, or until the page is left. After the user left, a toast says
  what is detached, without "Undo".
- **"Correct" and "Delete song"** (`outline`) stand last on the page, as "Change" and "Delete" do on that of an
  [entry](#the-page-of-an-entry). "Correct" opens `songs/CorrectSong`; when another song has the names, the refusal there
  has a link to that song. The question before a song is deleted says how many links and notes go, that all files stay in
  their folders and in the Library, and that the song does not come back by itself. Then a toast says so on the page of the
  songs, whose heading takes the focus.
- **Changes without a form** (detaching, undoing, deleting) go through `composables/useSongChange.ts`, one at a time: a
  refusal stands where it was asked for, what is no more loads the page again with a toast, and an answer that comes after
  the user went to another song changes nothing there.
- **No song at the address**, or one of another user: an `EmptyState` "Song not found" in place of the page, with a link
  to the songs.

### Adding a file

`songs/AddFile` sends one file to a song, from the page of the song or from the start page.

- **The file comes first.** The app checks its ending, that it is not empty and its size (`songs/files.ts`), and says at
  the field what is wrong. The file input has no `accept`: phones do not know the type of a `.gp` file and would not let
  the user choose it.
- **On the start page** title and artist appear with the file, both required. The name of the file without its ending is
  proposed as the title at once, and what the file says replaces it when the server has read it, but never what the user
  typed. Confirming makes or finds the song, then sends the file. When that fails the song stays, and the form says so.
- **The library** is named when there is one, and is a select when there are several.
- **While it is sent** a `<progress>` bar shows how much has gone out, with the percentage beside it, hidden from screen
  readers. The `role="status"` below says only "Sending the file…" and then "The file is sent. Adding it to the song…",
  as each number would be read out. Cancel is "Stop sending" then, which leaves the form open. Closing the dialog or
  leaving the page stops it, too, and a toast says so.
- **When the connection is lost** the status says "The connection was lost. Trying again…", or "You are offline. Sending
  goes on when you are back.", and the bar stays where it is (`api/fileUpload.ts`). After the last attempt an alert says
  "The connection was lost. Try again to go on where it stopped."
- **After any failure** "Add file" is called "Try again". It goes on after a lost connection, and sends the file from the
  beginning after a refusal and when the server does not know what was sent any more.
- **When all has gone out** and the server does not answer, or does not know the upload any more, nobody knows whether
  the file was added: the text says so and to look at the song first. So does the text after stopping when the server
  had all of it. The page loads the song again behind the dialog. When that fails, it keeps what it shows, and loads
  again once the dialog closes. When the server says that the file is in the folder although something failed, its words
  take the place of the form, so that it is not sent again.

### The page of an entry

`pages/Entry.vue` shows a book, a course or a single file of the Library, at an address of its own.

- **Top**: the label of the kind, beside it the badge "Shared" (`library/SharedBadge`) when every user sees the entry,
  the title as the page title, the person, and in secondary text "Guessed from the name". Below them the description,
  with its line breaks.
- **The cover** (`library/BookCover`) stands to the right of these for a book with a file to read that is there. Its room
  (`h-28 w-20`, from `sm` on `h-36 w-24`) is there from the start and the image shows once it has loaded, so nothing moves
  then. A book without a cover has no frame, no stand-in and no broken image there. The image has an empty `alt`. Lists have no
  covers.
- **Parts**, each with a section title: for a book "How to read it" ("On paper", and the files it is read with) and
  "What came with it" (all others); for a course "Files"; for anything else "File". A part without files is left out.
- **Files** are rows of a bordered list (`rounded-lg border border-border`, each row with `border-b px-4 py-1`): the
  name, which breaks and is the control of the [file](#files-and-the-player), and below it in secondary text what else
  there is to say. For a missing file "Missing" stands first, in `text-warning`, then since when, and its last place in
  the library; it has no control, and cannot be removed by itself.
- **An entry whose files are all missing** says so below its title in a `warning` box (`library/MissingFiles`): since when
  none is there, the last places by folder, and that it comes back by itself with the files. In the box is the one action,
  "Remove from the Library" (`outline`), for who may change the entry. The question before it names what was corrected,
  says when decisions about its folders go with it, and of a shared entry that it goes for every user. When the files
  came back meanwhile, the page shows them and says why the entry stays. A book that its user added by hand or owns on
  paper has no such box, as the book is there: only its files say that they are missing.
- **A library that cannot be reached** makes nothing missing. Above the files the entry says it once for each such library
  that holds files of it, as on the Library page. Its files keep their controls.
- **Folders** stand below the files that are in none, in one bordered box: native `<details>` with a common `name`, of
  which the browser keeps one open. The only folder is open from the start. A `<summary>` is a 44 px target with a
  chevron that turns, the path of the folder, which breaks, and the number of files; its focus outline is drawn inside.
  A folder that is opened is scrolled back into the window when a long one above it closed. The library is named only
  when the files come from more than one.
- **Changes**: "I own a paper copy" stands below "How to read it" for a book with a file to read; without one it is a
  paper book anyway. On a shared book "Everyone sees this change." stands below it, as its description. "Change" stands
  last, and beside it "Delete" for a book that was added by hand. The question before it also says, when a decision
  joined something to that book, that the decision goes with it and what was joined is separated from it. Nothing here
  is offered on a shared entry to who is no administrator, and nothing says so. After a deletion a toast says so on the
  Library page, whose heading takes the focus.
- **Corrections**: "Change" opens a form with the kind (only those that the server takes: an entry with several files is
  a book or a course), the title, the person, named after the kind, and the description. Below a corrected field stands
  what the files say, with "Use this", which puts that into the field; saving then takes the correction back. Only what
  was changed is sent. A book that was added by hand has nothing that was read, and no kind to choose. For a shared entry
  the form says once, as plain text, "Everyone sees this change."
- **"Songs"** stands below the files and has the songs of the user that have the entry, in the rows of a [list of
  songs](#the-start-page) without the kinds, or "It is in none of your songs yet." An entry is detached on the page of the
  song, not here. The part is there for everyone, also at a shared entry, as songs are the user's own.
- **"Make it a song"** (`outline`) is there for a tab, track, video or document that has no song. One press makes the song
  or finds the one of that title and artist, adds the entry and leads to the song; a toast says which it was
  (`composables/useMakeSong.ts`). The artist is that of a tab or a track: the teacher of a video and the author of a
  document are none. An entry that has a song by now leads to that one. A refusal is an alert above the button, and
  says so when the song is there already and only the entry is not in it; the next press goes on from there.
- **"Add to a song"** (`outline`) is there for every entry and opens `songs/AddToSong`: the search of the user's songs, a
  field for a note, "New song", then the songs, all by artist before anything is typed. "Add" attaches the entry and
  closes the dialog, a toast names the song, and the page lists it. A song that has the entry says "Has it already" in
  place of the button. "New song" opens `songs/NewSong` over the dialog with the words that were typed, and the entry goes
  to the song that it makes or finds. A refusal stands below the song that was pressed, or above "New song".
- **"Where it comes from"** lists the folders and files that the entry consists of, for who may change it, and says that
  files on the server are never moved or changed. One that is there by a decision says "Sorted by hand", with the folder
  that was decided about when that is further up, and has "Separate", which takes the decision back. One that a reading
  joined says "Joined by itself, as title and author are equal" in the same place, and has the same buttons. Each has "Sort
  differently" ([The list to sort](#the-list-to-sort)). Both ask before corrections are lost, as there. When the
  entry is gone then, the page leads to the Library, and a toast says why.
- **No entry at the address**, one of another user, or one that is no longer shared: an `EmptyState` "Entry not found"
  in place of the page, with a link to the Library.

### The list to sort

`pages/ToSort.vue` lists what the layout has no place for, and what was decided.

- **What waits** is a `<ul role="list" class="grid grid-cols-1 items-start gap-3 lg:grid-cols-2">`, one item for a
  folder with everything in it. An item is a bordered box (`flex min-w-0 flex-col items-start gap-2 rounded-lg border
  border-border p-4`) with its path (`library/PathName`), the library when the user has several, the badge "Shared"
  (`library/SharedBadge`) for one that everyone sees, how many files of each kind lie in it, a few of their names, an
  `outline` button "Sort" and for a folder a link "Open" that looks like it and leads to [its
  page](#the-page-of-a-folder), both with `aria-describedby` on the path. A line above says how many wait, in a
  `role="status"` that is always in the page. Without any, an `EmptyState` says what comes here, and to a user without
  a library where it comes from.
- **The dialog** (`library/SortDialog`) is the same here and on the [page of an entry](#the-page-of-an-entry): one group
  of radios with a hint each, and one Save. It says that nothing is changed on the server. Choices that would make
  nothing of a file, or what the entry is already, are not shown (`library/sorting.ts`). "Belongs to a book or course"
  opens the search below it, which lists the first ones before anything is typed, only shared ones for a shared library
  and else only those of the user; the one that was chosen takes its place, with "Choose another". For a shared library
  the dialog says once, as plain text, "Everyone sees this change."
- **What a choice would make** is said before it is saved, where the user cannot foresee it: for "Songs by artist" and
  "One song" how many songs by how many artists come of the folder, or how many of them have no artist, and "Such as"
  with up to five of them (`library/SongPreview`). It stands below the whole group of choices and above the buttons, one
  place for both, as below one choice it would read as the result of that one. It is a `role="status"` that is always
  there for a folder, so it is read out and the focus stays. Another choice asks anew, and a late answer for an earlier
  one is dropped. Save never waits for it, also when it fails.
- **One level too high.** When the server names an artist that would be a song, the same `role="status"` ends with "The
  tabs say that The Placeholders is an artist, not a song. Are the artists one folder further down?" and a link "Open
  Tabs" to [the page of the folder](#the-page-of-a-folder) that is being sorted, where the folders in it are. It closes
  the dialog, and on that very page it does only that. It is a question and no warning: Save works as before.
- **Corrections are not lost unasked.** When the server says that a decision, or taking one back, would delete an entry
  on which something was corrected, a `ConfirmDialog` over the page or the dialog asks "Lose corrections?"
  (`library/LossDialog` with `composables/useLossQuestion.ts`). It does not say whose they are, as in a shared library
  another administrator can have made them. "Cancel" leaves everything as it was, with the focus on the button that was
  pressed. An entry without corrections goes unasked, as it can be made again.
- **After a decision** the item goes, a toast says what became of it with a link to the entry, and the focus is on the
  title of the page.
- **"What was decided"** is a bordered list below: the path, the library and the badge "Shared" as above, what it became
  with a link to the entry, below that "Joined by itself, as title and author are equal" for what no user decided,
  "Undo", and "Open" for a folder.
- Each list has its own `LoadFailure` and "Show more", as [a search](#a-search-and-its-results) has.

### The page of a folder

`pages/LibraryFolder.vue` lists what is directly in a folder, to sort a part of it differently. It belongs to the
section To sort.

- **The address** has the library and the path (`?library=&path=`), as a name can hold any character. Another address is
  another page: the list of the folder before goes at once, and the focus is on the title.
- **The way there** stands above the title: a `<nav aria-label="Folders above">` with an `<ol role="list">` of links,
  "To sort" first and then each folder above, with a slash between them that a screen reader skips. The title is the
  name of the folder alone.
- **A name from the disk** that stands in a line with other text is in a `<bdi>`, so that one that is written from
  right to left does not turn the text around it.
- **The folder itself** says below its title what it counts as, in the words of its parts, with "Sort" beside it, which
  is described by the title. Nothing is said of a folder of which nothing can be said as a whole, such as `Books`, and
  one whose files are all missing has no "Sort".
- **The parts** are the rows of one bordered list, folders first: the name, how many files of each kind, and what it
  counts as, "Waits to be sorted" or a choice of the dialog, with "as the folder Tabs" when a decision further up says
  so. The badge "Sorted in parts" (`neutral`) stands beside that when something in the folder was sorted differently,
  and alone when there is nothing else to say. Each row has "Sort", and a folder "Open", as in the list to sort. An
  e-book or another file among single entries is "Found by its name only". A book or course is called what the Library
  shows, the corrected kind included. As on the page of an entry, the dialog leaves out what the part is already: the
  book or course that its own decision or the layout made of it, and "single" for a file, or for a folder that is that
  by the layout.
- **After a decision** the row stays, so the focus goes from its button to the title: what is said there is new for the
  whole list. "What was decided", a link above the list, leads to the section of that name on the page To sort
  (`#decided`), with "Undo". Its heading takes the focus once the lists are there, or the title when nothing is decided.
- **Nothing to show**: "Nothing in this folder" when all its files are missing, "Folder not found", and "You cannot sort
  this folder" with the reason of the server.

### Files and the player

The server says what a file opens as (`opens_as`), and `library/FileControls.vue` shows it.

- **The control** is the name of the file, or in a result the word "Play", "Open" or "Download", as a link stands on its
  own (`linkClass`), after a sign (`Play`, `ExternalLink`, `Download` of Lucide). Audio and video have a button that
  plays, a PDF a link that opens a new tab, any other file a link that downloads. Its `aria-label` says both the verb and
  the name. What plays or opens has a small link "Download" beside it.
- **The player** (`library/MediaPlayer.vue`) is a region named "Player", fixed to the bottom of the window above the bar
  of the sections, with a line on top: the name (two lines at most) and a close button, the `audio` or `video` element
  with the controls of the browser, "Next" (`outline`) and "Download". A video is at most half as high as the window.
  The player leaves at least 6 rem of the window to the page, and scrolls inside where it needs more, as with large text.
  There is one player on a page. Opening another folder does not stop it; leaving the page ends it.
- **A press on a file** starts it from its beginning. The focus stays on the file, which is brought back into sight when
  the player comes over it. At the end nothing starts. "Next" plays the next file of the same folder that plays and is
  there; without one, and in the results, there is no such button.
- **The row of the file in the player** is on `accent`, says "In the player", and its control has `aria-current`. After
  it Tab reaches "Go to the player", a button that shows only with the focus, as the player stands behind all files.
- **Room**: the player gives its height to `--player` of `style.css`, so that the end of the page and a control with the
  focus come above it.
- **Closing** gives the focus to the file that was played, to its folder when that is shut, or else to the page title.
- **What cannot be played** is an error alert in the player in place of the element, which says that the file may be
  gone or its folder out of reach, and to download it. The
  player announces nothing else, as it would be heard over the music.
- **A link to a file that is not there** is followed by the browser, which tells the page nothing. The page asks the
  server with each press (`composables/useMissingFile.ts`) and says in an error toast that the file is missing, or its
  folder out of reach. The link does not wait for it, and other failures are not told.

### Icons

The icon set is Lucide, through `@lucide/vue`: each icon is imported by its name, has `aria-hidden="true"` (the
component sets it) and always stands next to words that say the same, or beside a name whose `aria-label` says it.
Buttons have words, not icons. The product icon `/icon.svg` has `alt=""` because the name stands next to it.
`web/src/icons.test.ts` pins the icons and the manifest of `web/public`;
[DEVELOPMENT.md](DEVELOPMENT.md#changing-the-logo-or-the-icons) says how they are made. The close sign is
`<span aria-hidden="true">&times;</span>` inside a button whose `aria-label` names it.

### Loading, empty and failure

- **Loading** is a sentence, not a spinner: `<LoadingMessage text="Loading the notes…" />`, with the ellipsis character,
  in `muted-foreground`. Until the first answer the page shows only that (and what does not depend on it).
- **Loaded but empty** is an `EmptyState` with a title, a sentence on what will appear and, where the user can start
  it, an action. "Not loaded" (`null`) is never shown as "empty".
- **Failed** is `LoadFailure` with the sentence the page gives and Try again, unless no other try can help
  (`:retry="false"`). `usePageLoad` does the load, the retry and the focus.

## Interaction patterns

| Situation | What the app does |
|---|---|
| Something is lost, such as by a delete | Ask first with `ConfirmDialog`, which says what is lost. |
| Something is taken off a page that can be put back whole | Do it unasked, and say so in a box on the page with "Undo", as [the page of a song](#the-page-of-a-song) does. |
| Somebody is locked out, or something cannot be undone: disabling an account, ending sessions, revoking a link | Ask first with `ConfirmDialog`, which says what will happen. |
| Something is sent to another service (a wish or a note to an AI provider) | No page does this yet. Only when the user starts it; ask for consent the first time with `ConfirmDialog` and `consent`, which says what is sent and to whom. |
| Something was made by an AI | No page shows such a thing yet. It is marked as generated wherever it is shown. |
| Editing a document or an entry | Explicit save: the form is saved whole with Save. Typing is never sent by itself, but for a [search](#a-search-and-its-results), which changes nothing. |
| What the screen shows after a change | What the server answered, never a guess: no optimistic update. |
| A file is sent | The request goes through the client of the API with `asUpload` of `api/upload.ts`, which tells how much has gone out. One for a song goes in parts, and on after a lost connection, with `fileUpload` of `api/fileUpload.ts`: see [Adding a file](#adding-a-file). |
| A request runs | The button that started it gets `v-unavailable="busy"` and keeps the focus; text fields get `readonly`, and a select, which has no such state, `disabled`. A status says what runs where it takes time ("Saving…"). |
| The server is throttling or busy | The codes `throttled` and `busy` get a sentence that says when to try again, from the `Retry-After` header (`composables/pageRequest.ts`). |
| A page has just signed the user in | `composables/useEnterApp.ts` goes on to the application. When who is signed in cannot be read, the page says so and offers Try again. |
| A change is refused with `reconfirmation_required` | `SignInAgain` stands where the change was asked for. |
| What the instance offers to sign in with decides what a page shows | `composables/useSignInProviders.ts` asks for it and says whether it is on its way, failed or known; unless it is known, it gives no value that a page could take for a fact. While it is on its way the page says that it loads; after a failure it offers another try where something depends on it, and claims nothing about password sign-in or the providers. The sign-in and link pages keep the password form then, as the server refuses what is off. While password sign-in is off no password field is shown and no text sends the reader to a password. |
| The browser leaves for an identity provider | By a link (`ProviderLinks`). What has to outlive the way there is kept in the tab's session storage, the page to return to (`composables/returnPath.ts`), what was being linked and that a join was started (`composables/providerTrip.ts`); a code of failure in the address is put into words (`api/oidcFailures.ts`) and removed. |
| The browser asks the device for something, such as a passkey | A `role="status"` says "Waiting for your device…", and the controls are unavailable. A dialog that the user closes is no failure: nothing is said. Leaving the page closes it (`AbortSignal`, `api/passkeys.ts`). Nothing is asked of a device before the user presses the button. |
| The user is about to be signed out | The server is asked right before whether they could sign in again (`composables/useSignInAgain.ts`), and "not known" counts as "could not". Whoever could not is told so: they are not offered a sign-out to sign in again, and are warned before one they ask for. |
| A request of the signed-in user is answered `401` | The page calls `useSessionEnded()` (`composables/useSessionEnded.ts`), which says that the session ended and leads to the sign-in page, to return afterwards. It does nothing when the same user is signed in again by then. |
| The answer to a form comes after the user left the page, or closed its dialog | A refusal is a toast that says what did not work, then why (`composables/useGoneRefusal.ts`); a success is a toast already. |
| A field is refused on a page with more than one form | The focus goes to the field only from that form or when it is lost (`focusRefused`); a user who moved on is left there. |
| The server refuses | The `detail` of the problem (`application/problem+json`) is shown as it is for a 4xx answer; the messages of `errors[]` go to their fields. A 5xx answer says "Something went wrong on the server. Try again.", no answer "The server did not answer. Try again." (`composables/pageRequest.ts`). |
| After an action, whatever the answer | `focusAfterAction(() => button, () => heading)`: the focus stays on the control that started it, or goes to the heading of its section when that control is gone or disabled, unless the user moved it meanwhile. An action that ends on the page of a song goes there with `composables/openSong.ts`, which gives the focus to the title once the song is loaded. |
| Unavailable controls | `v-unavailable` (`directives/unavailable.ts`) in place of `:disabled`: `aria-disabled="true"`, looks disabled (the button recipe), keeps the focus, ignores presses and Enter. Native `disabled` only for a control that stays unavailable for a reason the page explains. |
| Something changes that the user did not do | It is announced: a `role="status"` that is always in the page, so that new text is read. A `role="alert"` holds only the message, never its buttons. |

## Writing UI text

- **Plain and direct.** Short sentences, everyday words, the user is "you". Say what happened and what to do. Explain a
  consequence before it happens.
- **Sentence case everywhere**: headings, buttons, labels, menu items. Names keep their capitals (ToneSmith, AI).
- **Buttons** start with a verb and name the thing when it is not obvious: "Save name", "Delete this note", "Try again".
  The confirm button of a question repeats its action.
- **Questions** of a `ConfirmDialog` are titles that end with a question mark: "Delete this note?".
- **Success** is a whole sentence in the present: "The note is deleted."
- **Progress** ends with the ellipsis character: "Saving…", "Loading the notes…".
- **Failure** says what failed, without blame and without codes. A load failure names what could not be loaded.
- **Empty states** say what will appear and how.

Texts that the server owns are not written again in the app where it can show them. Where the app must hold its own copy
of a server table, limit or sentence, it keeps it in one module, and a unit test reads the source and fails when they
differ.

## Accessibility checklist

For every new page and component:

- [ ] One `<h2>` per page (`title-page`; `tabindex="-1"`, `ref="heading"`), `<h3>` for its sections, no level skipped,
  an empty list included. A page of [Settings](#settings) starts one level lower.
- [ ] The page is a `<section aria-labelledby>`; landmarks come from the shell; a box that scrolls sideways is a named
  region with `tabindex="0"`.
- [ ] Every control has a visible label or, for a button with no text, an `aria-label`; a row's buttons name their row.
- [ ] Every control is at least 44 px high (`min-h-11`), reachable by Tab in reading order, used by keyboard alone, and
  shows the focus.
- [ ] Busy controls use `v-unavailable`, and the focus is placed with `focusAfterAction` after every answer.
- [ ] Field errors are linked with `aria-invalid` and `aria-describedby`; form errors are `role="alert"`; changes are
  announced through a `role="status"` that was already in the page.
- [ ] Dialogs use `useModalDialog`; nothing else traps or moves the focus.
- [ ] Only theme tokens; any new pair of text and background is in `themes.test.ts`.
- [ ] Only Tailwind utilities and the classes of this guide: `web/src/classGuard.test.ts` fails on a class that only DaisyUI
  had, such as `btn` or `text-error`, in a class attribute of a `.vue` file.
- [ ] Nothing scrolls sideways at 360 px; long words break.

How it is tested:

| What | Where | How |
|---|---|---|
| Behaviour, texts, ARIA attributes, focus calls | `*.test.ts` next to the code, Vitest in jsdom | `task web:test`, or `npx vitest run <files>` from `web`. The API is answered by `stubApi` of `web/src/testing/apiStub.ts`. |
| Colours of the themes | `web/src/themes.test.ts` | Computes contrast and distance from the values of the tokens, see [Rules](#rules). |
| axe, both themes | `expectNoViolations(page, { within })` of `web/e2e/helpers.ts` | Also fails on text whose contrast axe could not measure. `within` checks an open dialog. |
| 360 px and 44 px | `expectToFit(page, 360)` of `web/e2e/helpers.ts` | The page is no wider than the screen; every control of a form fits and is at least 44 px high. |
| Every screen | `web/e2e/shell.spec.ts` | Opens each screen at 360 and 1280 px in both themes and runs axe. No screen, menu or dialog there may ask another site for anything or break the Content-Security-Policy. A new screen is added to its `pages` list, or to that of the signed-out screens. |
| What a user does from start to end | `web/e2e/accounts.spec.ts`, `library.spec.ts`, `providers.spec.ts`, `security.spec.ts` | Against the built service, signed up with `web/e2e/signUp.ts`. |
| Focus after an action | `web/e2e/focus.spec.ts` | Presses the button of a main action, accepted and refused, with the API answered by the test. A new form is added to its tables. |
| Dialogs, focus, the top layer, toasts, the bar of the sections, the rules for later features | `web/e2e/components.spec.ts` on the harness pages `/__harness/dialog` and `/__harness/song` (`web/src/pages/dev/`) | For what jsdom does not model and no feature test reaches; see [DEVELOPMENT.md](DEVELOPMENT.md#adding-a-page-for-a-component-test). |

End-to-end tests run with `task test:e2e` against the built service.

## Building a new page

1. Find the page in the spec and the API it calls in `api/openapi.yaml`; the app adds no rule of its own.
2. Add the route to `web/src/router.ts`: no dot in the last segment. The component goes into `web/src/pages/`, in a
   folder for its area. A page that is a new section of the app has `meta.section: { label, icon }` in its route, with
   an icon from `@lucide/vue` (`NOTICE` has the entry for them). The navigation lists the sections in the order of the
   routes: Songs, whose page is the start page at `/`, Library and To sort.
3. Write the unit test first, next to the page, with `stubApi`.
4. Build the page as a `<section aria-labelledby>` with its `<h2>`, load it with `usePageLoad` (or, where it needs
   more, with `latestLoad` and `useRetryLoad`, as `admin/Users.vue` does), and show loading, `LoadFailure` and
   `EmptyState`.
5. Use the shared components and the classes of this guide: tokens only, `min-h-11` on every control, forms as in
   [Forms](#forms), `v-unavailable` and `focusAfterAction` for every request, `ConfirmDialog` before a loss, a toast for
   a success the page does not show otherwise.
6. Write the text in sentence case, as [Writing UI text](#writing-ui-text) says.
7. Add the screen to `web/e2e/shell.spec.ts`, and write an end-to-end spec with `expectNoViolations` and `expectToFit`
   for what it does.
8. Check it at 360 px and at 1280 px in both themes, by keyboard alone.
9. Update the document in `docs/` that describes the page, and this guide if the page adds a pattern.

## Rules for later features (no page uses them yet)

The rigs of [ROADMAP.md](ROADMAP.md) bring knobs. `web/src/pages/dev/SampleSongPage.vue` shows these rules, and the
filled block of a rig, with made-up data, at `/__harness/song` of the development server. No component for them is
shared yet: the feature that needs such a part builds the component, and the sample page goes then.

### Knobs

A knob is a dial with its name (`font-semibold`) and its value written below, centred, `w-20`. The dials of one device
stand in the order of its panel, in a row that wraps (`flex flex-wrap gap-4`).

- The dial is an SVG with `aria-hidden="true"`, `viewBox="0 0 48 48"` and `size-16 fill-none`: a circle (`r="21"`,
  `stroke-width="2"`, `stroke-input`) and a pointer from the middle to the top (`y2="7"`, `stroke-width="4"`, round
  ends, `stroke-foreground`). It has no colour of a kind.
- The pointer is turned with the `transform` attribute, `rotate(angle 24 24)`: the content security policy allows no
  inline style. The text carries the value, so the drawing adds nothing for a screen reader.
- A numbered knob goes from 0 at 7 o'clock to 10 at 5 o'clock (`angle = value * 30 - 150`) and reads "6 of 10". A knob
  without numbers is read as the hour it points at (`angle = hour * 30`) and reads "2 o'clock".
- The dials are a `<dl>`: the drawing stands inside the `<dt>`, before the name, and the value is the `<dd>`.

### The rig settings of a song

They are a page of their own of the section Songs, beside [the page of the song](#the-page-of-a-song), and come with the
rigs. This layout is a starting point, as Rigs is not designed yet: the spec of the feature may change it, and the guide
is corrected in the same commit. The rules for [kinds](#kinds-of-material) and [knobs](#knobs) are not a starting point:
they hold. The marks and controls of generating (which rig, the hint, what was generated or changed, an unconfirmed
tuning, what the settings are based on) belong to the spec of Rigs.

- **Navigation**: a song has none until then. With the second page, a `<nav aria-label="Song pages">` with the links to
  the two stands below the artist. They look and are marked like those of the [Settings](#settings) navigation and stand
  in a row at every width.
- **Parts**: one for each device, in the order of the chain, headed by its name, with its dials. The tuning comes first.
  It and every control that is not a knob (a switch, a choice, a preset) are facts in a description list
  ([Page structure](#page-structure)). The result is marked with a `neutral` badge "Generated". The song's tab, lesson,
  book page and last note are filled blocks in a column: beside the settings from `lg` (`lg:w-56`), below them on a
  narrower screen.
