# Quickstart: checking the design system and the navigation

## Prerequisites

`mise install`, `task setup`, Docker for the development database. See [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Automated

| What | Command | Expected |
|---|---|---|
| Tokens, recipes, components, pages | `task web:test` | All pass; the tests of the accounts keep what they assert about behaviour |
| Types, build | `task web:build` | No error; no `data:font` in `web/dist/assets` |
| Lint | `task web:lint` | No finding |
| Screens in both themes at 360 and 1280 px, bottom bar, focus | `task test:e2e` | All pass, axe finds nothing |
| Everything, once at the end | `task check` | Passes |

## By hand, with `task dev`

1. **Look**: open `/sign-in`, sign in, open each page of the settings. Every page has the white ground, the large title
   and the same buttons and fields. Nothing looks like the former look.
2. **Navigation, wide**: on `/`, Songs is marked in the top bar. On `/settings`, no section is marked. Library, Rigs
   and To sort are not there.
3. **Navigation, narrow**: at 360 px the app has no bottom bar, as there is one section. Open `/__harness/navigation`:
   four sections stand at the bottom. Scroll to the end: the last line can be read. Tab through the page: the focused
   control is never behind the bar. Show a message: it stands above the bar.
4. **Sideways**: the same page at 640 by 360: the bar is lower, with the names beside the icons. A window of 720 px or
   more, such as 800 by 360 or an unfolded phone, is a wide one: the sections stand in the top bar.
5. **Theme**: switch the device between light and dark with System chosen, then choose each. Reload in the dark theme:
   no white flash.
6. **Large text**: set the text of the browser to 200 %. Everything can be reached.
7. **Requests**: on the built app (`bin/tonesmith` or the image), as the Vite server of `task dev` sends no
   Content-Security-Policy: in the network panel, every request goes to the instance; the console has no message about
   the policy.
8. **Sample**: open `/__harness/song` in both themes. The six kinds can be told apart, and the error and the warning do
   not look like a track or a book.

## On a real phone

Steps 1, 3, 5 and 8 on an Android phone in Chrome, and where one is at hand on an iPhone in Safari, as a small window
does not show the bars of the browser and the gesture area.

## Size

`gzip -c` of the script, the styles and the Latin font file in `web/dist/assets` add up to at most 138 KB (SC-007).
