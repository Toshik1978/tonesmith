# ToneSmith Roadmap

What is left to build. What ToneSmith does today is in the [README](../README.md) and the documents of
[docs/](README.md); the decisions that every change follows are in [ARCHITECTURE](ARCHITECTURE.md#decisions), and the
constitution (`.specify/memory/constitution.md`) governs all of it.

The items carry no dates; the numbers give the order. An item that is picked up starts with a brainstorm, where its
intent, its size and its open questions are settled; [CONTRIBUTING](../CONTRIBUTING.md#starting-a-feature) says what
follows from it. Every record of these items belongs to a user of the accounts that there are.

The sections Library and To sort are built, and the app opens on the Library. Songs and Rigs join them in the navigation
when they are built. The order is then Songs, which becomes the start page, Library, Rigs and To sort.
[DESIGN](DESIGN.md#rules-for-later-features-no-page-uses-them-yet) says how their pages show the kinds of material, what
is missing and knobs.

## Direction

A player owns more material than they can keep in their head: tab files, books, backing tracks, courses they paid for,
and more than one way to plug in a guitar. ToneSmith answers one question about it: **"I remember the song. Where is
the tab, where is the lesson, and how do I set my rig for it?"**

- **It finds and prepares; it is not a practice tool.** The player has a tab program, an amplifier and an audio
  interface for that. A track, a video or a PDF opens in the app, plainly. Speed, loops and tabs on the screen stay
  possible later and are not designed out.
- **The song is the centre.** Tabs, lessons, rig settings, tracks, book pages and notes attach to a song.
- **A song needs no files.** It can be only a title. Somebody who reads tabs on a site they subscribe to can still ask
  for rig settings and keep the links.
- **What is missing is shown.** A song without a lesson says so, and offers the one action that fills the gap.
- **Nothing about gear or sites is hardcoded.** Rigs, their devices and the sites to search are the user's
  configuration.
- **A book is a centre too.** Much of what a player owns belongs to a book or a course, not to a song: a paper book has
  tracks, an e-book has a disc.
- **The app files, the user corrects.** It identifies what it can by itself and asks only about the rest.

## 1. Songs

A song with its title and artist, what the library has for it, and links attached to it.

- Songs are created from what the tabs in the library say, without a question for each one. One tab file can hold
  several songs.
- Typing a title finds the song, or offers a new one, which is saved as soon as something is added or generated.
- A song has two pages: "What you have" and "Rig settings".
- A link can be a tab, a lesson, a track or a page about the song. A link to a tab counts as a tab.
- A lesson of a course can be linked to a song. The catalogue of courses is [an item of its own](#5-courses).
- **Search sites** are a list in the user's settings, each a name and a search address into which the title is put. The
  app opens the site in the browser, where the user's own subscription applies. It does not sign in there, read the
  results or copy a tab (principle II).
- Open: how two songs of the same title are told apart, and how versions of one tab are grouped.

## 2. Search inside books

The search of the library also covers the text of e-books and PDFs, and says the book, the chapter or page, and the
sentence around the match.

- The app shows the book at the place that was found.
- The text of a PDF can be read by [docling-serve](https://github.com/docling-project/docling-serve), as an optional
  service beside ToneSmith; its answer names the page of each piece of text. That needs an amendment of the constitution,
  which allows no companion services. Without the service, PDFs are found by title and name as before.
- Text recognition for scanned pages comes with it or later.
- Open: how the search by words treats several languages, and whether a search by meaning, which needs an AI model, adds
  enough to it.

## 3. Rigs and generated settings

### Rigs

A rig is a chain of devices in order, and a device is a list of controls. That covers one amplifier that does
everything as well as a board of pedals. The section Rigs holds the user's rigs, with "+ Add a rig".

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

## 4. TONE3000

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

## 5. Courses

A course that the user bought on a site is catalogued, not copied: the course, its lessons, their links and topics, and
whether a lesson was watched. The videos stay with the seller. A course whose files are in a connected folder is in the
library already.

- Open: whether a course is entered lesson by lesson or from a pasted list, and how a course in the library and its
  catalogue become one.

## Notes

The user's own notes, alone or attached to a song, a tab, a book, a track or a rig. The last note of a song shows next
to its rig settings. A first, plain form can come with songs.

## Later

- Files of users who have no folder on the server: uploading in the browser, or a small program that sends changes from
  their computer. An uploaded file is kept byte for byte (principle III). Open: how a browser hands over a large folder,
  and limits on size and storage.
- AI that proposes how to file what the layout of the folders does not say. It sees names of files, so the user starts
  it and is told what is sent.
- Progress in a book, such as the day of a plan of exercises.
- Looking inside disc images: their list of files, and playing a video DVD.
- Key and tempo from the sound of a track, and filters by key, tempo and tuning.
- Playing: a large tab that is read from a distance, a backing track with loop and speed, and a session made of several
  songs.
- Reading books in the app, and where the user is in each.

## Export

A user can already [download their data](DATA-EXPORT.md) in documented, open formats and delete their account
(principle III). Each item above adds its part to both when it is built.
