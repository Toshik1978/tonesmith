# Research: Design system and navigation

## 1. The base of the components

**Decision**: shadcn-vue on Tailwind CSS 4 replaces DaisyUI. Its code is copied into the repository and restyled.

**Rationale**: DaisyUI has styles but no behaviour, so every menu, dialog and search field is written here. The coming
features need more of it, first a search field with suggestions. shadcn-vue gives such components as code that can be
restyled, on Reka UI, which has the keyboard and focus behaviour. The change is cheapest now, while only the account
pages exist.

**Alternatives considered**:

| Alternative | Why not |
|---|---|
| Keep DaisyUI | Can produce the look, but the behaviour stays ours to write. |
| Nuxt UI 4 | In a test page under our Content-Security-Policy its colours (an injected style) and its icons (requests to an outside service) were blocked. The page needed about 200 KB of compressed script; the whole app has 77 KB. |
| PrimeVue 5 | Needs a licence key; the free tier is renewed each year. Not fit for an MIT project that others host. |
| Vuetify | Material Design, which would have to be undone. |
| All components of our own | The most work, and the behaviour is easy to get wrong. |

Reka UI 2.13 was tried under the same policy: select, dialog, menu, slider and tabs worked, and axe found nothing. One
style was blocked, which hides the scrollbar in the list of a select. When that component comes, `style.css` does the
same in its place.

## 2. What of it this feature takes

**Decision**: Recipes, not components. A recipe is a function that gives the classes of a variant, such as
`buttonVariants({ variant: 'destructive' })`, used on a native element. `button`, `alert`, `badge` and the fields get
one. Reka UI, `@vueuse/core` and `cn` are not added yet.

**Rationale**: The account pages have native buttons, fields and dialogs with tested refs, focus handling and
`v-unavailable`. With wrapper components each ref would hold a component instead of an element, and the native checkbox
would become a button with a role. That is a change of behaviour for no gain that a user sees. shadcn-vue itself
offers its button as such a recipe for links. The dialog, the menu and the toasts have code that is tested, and stay.
What a component brings beyond its styles is needed first by the song search of the next feature; Reka UI and the
helpers of shadcn-vue come with it (constitution VIII).

**Alternatives considered**: Copy all components now and change the pages to them: about 700 more lines and four more
packages, and all of it would need new tests. Classes in `style.css` (`.btn`): no types, and copied components could
not use them.

**New dependency** `class-variance-authority` 0.7 (Apache-2.0): variants with types. A plain object could do it, but
components that are copied later import `buttonVariants` in this form.

## 3. Themes

**Decision**: Each token is declared once in `:root` as `light-dark(<light>, <dark>)`. `color-scheme` chooses: `light
dark` follows the device, and `data-theme` on `<html>` fixes one. The names are those of shadcn-vue (`background`,
`foreground`, `primary`, `destructive`, `border`, `ring`), declared as `--color-*` in `@theme static`, from which
Tailwind makes the utilities.

**Rationale**: One list instead of two that can drift, and the test reads both values from one line. The stored choice
and the values of `data-theme` (`tonesmith-light`, `tonesmith-dark`) stay, so nobody loses their choice. Copied
components work with the names as they are.

**Tried**: Built with Tailwind 4.3 and checked in Chromium and Firefox: device light and dark, each with no choice,
light and dark. All six gave the right colours. Safari's engine could not be started on the development machine, so it
is checked by hand.

**Alternatives considered**: The `.dark` class of shadcn-vue: needs a script to follow the device before the first
paint. Two blocks of values and a media query: the dark values would stand twice.

**While both exist**: DaisyUI works without a theme of its own when its colour names refer to the new tokens
(`--color-base-100: var(--color-background)`). A build of the present app with such a block showed the new colours on
its pages. The tokens must not be named `--border` and the like, as shadcn-vue does it, because DaisyUI uses `--border`
for a width.

**First paint**: A module script does not hold back the first paint. With dark stored on a light device and the app's
script 1.5 seconds late, Chromium painted a white page before the app had set the theme. So a small classic script of
the app's own, `web/public/theme.js` in the head, applies the stored choice first; the content security policy stays as
it is. A `first-paint` entry does not show this, as white is the browser's own background and leaves none. The test in
`web/e2e/shell.spec.ts` gives the browser another background colour and looks at the painted frames.

A `dark:` variant for copied components is declared when the first one uses it.

## 4. Font

**Decision**: Libre Franklin as a variable font from `@fontsource-variable/libre-franklin`, imported in `main.ts`, with
the fonts of the device behind it. The normal style only.

**Rationale**: The build copies the files under a name with a hash, and the service sends them with the right type and
a long cache already (`internal/httpapi/spa.go`). A browser loads only the character sets that a page uses: the Latin
one is 30 KB. Sets for further Latin, Cyrillic and Vietnamese letters load when a name needs them. `font-display: swap`
shows the text at once in a font of the device.

**Constraint**: The build must not turn a small font file into a `data:` address, which `font-src 'self'` forbids. The
files are larger than the limit of 4 KB for that, but the smallest sets may not be, so the build is told never to do it
for fonts, and a unit test of that build setting holds it.

**Alternatives considered**: The files copied into the repository: the same result, updated by hand. Google Fonts:
another site.

Body text is 1rem. The font is wider than most device fonts, so the 17 px of the drafts are not taken over.

## 5. Colours of the kinds and of the statuses

**Decision**: Each kind has three tokens: the fill, the text on it, and a line colour for the dashed outline. A status
is never a filled block: it is a pale box with a border, words and its own dark text. Only the button that confirms a
loss is filled with red.

**Rationale**: Measured on the values of data-model.md. The distance is in OKLab times 100; about 2 is the
smallest difference that can be seen side by side.

| Pair | Light | Dark |
|---|---|---|
| Track and error | 3.2 | 15.3 |
| Track and warning | 7.7 | 30.4 |
| Book and warning | 36.6 | 1.7 |
| Tab and primary | 6.2 | 23.6 |
| Closest two kinds (tab and lesson) | 13.5 | 13.5 |

So a track cannot be told from an error by its colour, nor a book from a warning in the dark. Moving the track towards
orange brings it to the warning, and towards pink to the lesson. The form has to make the difference (FR-012), and the
colours that the owner chose can stay.

The yellow of the book on white has a contrast of 1.7:1, too little for an outline that carries a meaning (3:1). Hence
the line colour, which for the book is a dark yellow.

The values are in [data-model.md](./data-model.md). All texts reach 4.5:1 and all lines 3:1.

**Sample page**: The rules for later features are tried on a page of the development server, with made-up data and the
checks of a real page. Placeholders in the app were rejected: they would be links to empty pages (FR-002) and would fix
details of features that are not designed. The sample makes no shared component; the features build those, and a part of
the sample goes when a real page covers it.

## 6. Navigation

**Decision**: One `<nav aria-label="Main">` in the top bar. Below the `md` breakpoint (45 rem) CSS fixes it to the
bottom of the window. It lists the routes whose `meta.section` gives a label and an icon. With fewer than two sections
it is not shown in a narrow window.

**Rationale**: One list in one place in the document: screen readers and the keyboard meet it at the same point in both
forms, and no script measures the window. The settings build their navigation from the router in the same way. The
breakpoint is in rem, so somebody with larger text gets the bottom bar earlier. It is 45 rem and not the 48 of
Tailwind, because an unfolded phone held upright is 755 px wide and has room for the sections in the top bar.

**Details**:

- The height of the bar is one token, `--bottom-bar`: 0 without the bar, 4 rem with it, 3 rem in a window lower than
  480 px and at least 480 px wide, where icon and name stand side by side; in px, because with a browser font of 32 px
  30 rem would be 960 px and an upright phone would count as low. The padding of the main area,
  `scroll-padding-bottom` (with 0.5 rem more, for the focus outline) and the toasts use it.
- Below `md` the columns have no gap and no side padding, and are at least 44 px wide, so that four names are whole in
  360 px with text at 200 %.
- `env(safe-area-inset-bottom)` is added to the token, so that everything that uses it counts it, and the bar has it as
  its padding below. `viewport-fit=cover` is not set, so a browser keeps the page out
  of the system area by itself where it does so today.
- A dialog lies in the top layer and covers the bar, as it covers the page.
- The keyboard on the screen lies over the bar in Chrome on Android; nothing is done for it.
- Four sections cannot be seen in the app yet. A harness page of the development server shows them, as
  `docs/DEVELOPMENT.md` describes for component tests. It goes when the second section is built.

**Alternatives considered**: A second row under the product name and a menu button, both compared by the owner on a
phone. Two navigations, one of them hidden: two landmarks and twice the markup.

**Icons**: `@lucide/vue` 1.96 (ISC). Each icon is a component in the bundle, only the used ones are included, and
copied components use the same set. Four icons drawn here would do for now, but the next feature needs more.
