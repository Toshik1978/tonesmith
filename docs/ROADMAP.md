# ToneSmith Roadmap

What is left to build. What ToneSmith does today is in the [README](../README.md) and the documents of
[docs/](README.md); the decisions that every change follows are in [ARCHITECTURE](ARCHITECTURE.md#decisions), and the
constitution (`.specify/memory/constitution.md`) governs all of it.

The items carry no dates; the numbers give the order. An item that is picked up starts with a brainstorm, where its
intent, its size and its open questions are settled; [CONTRIBUTING](../CONTRIBUTING.md#starting-a-feature) says what
follows from it. Every record of these items belongs to a user of the accounts that there are.

## Direction

A player owns more material than they can keep in their head: tab files, books, backing tracks, courses they paid for,
and more than one way to plug in a guitar. ToneSmith answers one question about it: **"I remember the song. Where is
the tab, where is the lesson, and how do I set my rig for it?"**

- **It finds and prepares; it does not play.** The player has a tab program, an amplifier and an audio interface for
  that. Playing in the app stays possible later and is not designed out.
- **The song is the centre.** Tabs, lessons, rig settings, tracks, book pages and notes attach to a song.
- **A song needs no files.** It can be only a title. Somebody who reads tabs on a site they subscribe to can still ask
  for rig settings and keep the links.
- **What is missing is shown.** A song without a lesson says so, and offers the one action that fills the gap.
- **Nothing about gear or sites is hardcoded.** Rigs, their devices and the sites to search are the user's
  configuration.
- **The app files, the user corrects.** An import identifies what it can by itself and asks only about the rest.

## 1. Design system and navigation

The look and the frame that the features below are built in. [DESIGN](DESIGN.md) describes the app as it is and changes
together with the code.

- **Navigation**: one bar on every page with Songs, Library, Rigs and To sort (with the number of files that wait), and
  the account menu. Songs is the start page.

  | Section | What it is for |
  |---|---|
  | Songs | Type a title. A song has two pages: "What you have" and "Rig settings". |
  | Library | Search and filter everything, for when there is no song in mind: a technique, a key, a tempo. |
  | Rigs | The user's rigs, and "+ Add a rig". |
  | To sort | The files that an import could not place. |

- **Look**: a white page, near-black text and the blue there is for actions; large, heavy titles; flat blocks without
  shadows. The dark theme covers the same pages.
- **One colour for each kind of material**, the same on every page and always next to the word. The starting point for
  the light theme: tab `#1f3fb8`, lesson `#6b2f8f`, rig `#0f5740`, track `#b8351a`, book `#f0be2c` with dark text, note
  `#dfe3ea` with dark text. This replaces the rule of a single accent. Blue is also the colour of actions, and red and
  yellow are close to those of errors and warnings, so the pairs need a check side by side.
- **What exists is a filled block, what is missing is a dashed outline** in the same colour.
- **Knobs are drawn** as dials with their value written below.
- The pages of the accounts take over the new look; what they do stays as it is.
- **Components** come from shadcn-vue, copied into the repository and restyled, on Tailwind CSS and Reka UI. They replace
  DaisyUI, which has styles but no behaviour. The Content-Security-Policy stays as strict as it is: no component may need
  an injected style or another site.
- Open: the colours of the dark theme, the navigation at 360 px, and whether the app ships a font of its own (the
  drafts used Libre Franklin) or stays with the fonts of the device.

## 2. Songs

A song with its title and artist, and links attached to it.

- Typing a title finds the song, or offers a new one, which is saved as soon as something is added or generated.
- A link can be a tab, a lesson, a track or a page about the song. A link to a tab counts as a tab.
- **Courses** are catalogued, not copied: the course, its lessons, their links and topics, and whether a lesson was
  watched. The videos stay with the seller.
- **Search sites** are a list in the user's settings, each a name and a search address into which the title is put. The
  app opens the site in the browser, where the user's own subscription applies. It does not sign in there, read the
  results or copy a tab (principle II).
- Open: how two songs of the same title are told apart, and whether a course is entered lesson by lesson or from a
  pasted list.

## 3. Rigs and generated settings

### Rigs

A rig is a chain of devices in order, and a device is a list of controls. That covers one amplifier that does
everything as well as a board of pedals.

- A device can sit in the effects loop of another one.
- A control is a knob (numbered, or read as an hour on a clock where the pedal has no numbers), a switch with named
  positions, a choice from a list, or the number of a preset.
- A device may load something instead of being set by hand: an amplifier capture (NAM) or a cabinet impulse response
  (IR). Which part is loaded and which is set by hand belongs to the device: some amplifiers load captures and cabinets
  but no complete preset.
- **AI helps to define a device and does not invent it.** The user describes the rig in words, and the AI proposes the
  controls. Each control shows where it comes from: a user guide, a product page, shop listings or the user. Where no
  reliable source is found, or sources disagree, the control stays empty and the user is asked. A manual can be uploaded
  as a source. Sources do disagree in real life: shops describe one switch of the same compressor pedal both as "single
  coil / humbucker" and as "attack / release".
- Everything can also be entered by hand, without an AI provider (principle VII).

### Settings for a song

- The user picks a song and a rig, and the AI proposes a setting for each control. Only controls that the rig lists are
  set, so a setting for a knob that does not exist cannot be shown.
- A title is enough. What is known besides it, such as the tuning in a tab file, is used, and the page says what the
  settings were based on. From a title alone the tuning is unconfirmed and marked so.
- The user can add a hint before generating, such as the part of the song or a live version, and can ask for a change
  in words afterwards ("darker, with more sustain").
- The result is marked as generated and as an approximation, never as an artist's documented setup (principle II). What
  the user changes is kept apart from what was generated and is not overwritten (principle III).
- The page follows the order of the chain, starts with the tuning, and can be read from a step away. Next to it are the
  song's tab, lesson, book page and last note.
- Settings that two devices could both apply, such as a cabinet simulation, are set on one of them.
- Before anything is sent, the page says what goes to which provider.
- Open: which AI providers, the limit on what it may cost, whether the AI may search the web for controls, and whether
  known devices are shared between the users of an instance.

## 4. Import and library

The user adds a folder, and the app files what is in it.

| Kind | What identifies it | What is often missing |
|---|---|---|
| Guitar Pro tabs | Title, artist, tuning, tempo and tracks from the file | Any of them, when the author of the tab left it out |
| Backing tracks | Title and artist from the tags, or from the file and folder name | Key and tempo |
| Books | Title and author from the PDF; its text, which makes its pages searchable | Everything, when the pages are scanned pictures |

- Songs are created from what the files say, without a question for each one.
- **To sort** lists only what could not be placed with certainty: no artist, no tags, a scanned book, the same file
  twice. Each entry says what is unclear and suggests an answer, and an answer can be undone.
- A guess is not stored as a fact: a file name that suggests a key leads to a question.
- Files are kept byte for byte as they were uploaded (principle III), and a tab is downloaded again to open it in the
  tab program.
- **Library** searches all kinds at once, filters by kind, key and tempo, and says why each result matched: a page
  inside a book, a tag, the key in the file.
- Open: which versions of the Guitar Pro format can be read and with which library, how a browser hands over a large
  folder, limits on size and storage, and how versions of one tab are grouped.
- Later: key and tempo from the sound of a track, and text recognition for scanned books.

## 5. TONE3000

[TONE3000](https://www.tone3000.com) is a public catalogue of NAM captures and impulse responses, which some amplifiers
load directly from the user's account there. Settings for a song could then name a capture and have it ready on the
amplifier. Until this exists, a rig setting can hold a plain link to a capture.

What its [API](https://www.tone3000.com/api) and [API terms](https://www.tone3000.com/api/terms) said on 2026-12-28:

- Sign-in is OAuth 2.0 with PKCE on behalf of the user, with a publishable key for the app.
- A capture can be marked as a favourite in the user's account (`PUT /api/v1/tones/{id}/favorite`). An amplifier that
  loads from TONE3000 can filter by these favourites (tried on a LAVA Studio), so a generated rig can put its capture
  there.
- There is a search with filters for gear, format and NAM architecture, but it is heavily rate-limited. The documents
  recommend their Select flow instead, in which the user picks the capture on TONE3000. The general limit is 100
  requests per minute.
- The catalogue must not be cached, mirrored or downloaded in bulk, and each capture has a licence of its creator.
- It is free for independent developers who promote TONE3000, and asks for its branding ("Powered by TONE3000"), a link
  to its catalogue and the name of the creator. Companies need an agreement.
- Open: whether a self-hosted open-source app counts as independent, whether each instance needs its own key, and
  whether independents may mark favourites. These are questions to TONE3000 before anything is built.

## Notes

The user's own notes, alone or attached to a song, a tab, a book, a track or a rig. The last note of a song shows next
to its rig settings. A first, plain form can come with songs.

## Later

- Playing: a large tab that is read from a distance, a backing track with loop and speed, and a session made of several
  songs.
- Reading books in the app, and where the user is in each.

## Export

A user can already [download their data](DATA-EXPORT.md) in documented, open formats and delete their account
(principle III). Each item above adds its part to both when it is built.
