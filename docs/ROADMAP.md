# ToneSmith Roadmap

What is left to build. What ToneSmith does today is in the [README](../README.md) and the documents of
[docs/](README.md); the decisions that every change follows are in [ARCHITECTURE](ARCHITECTURE.md#decisions), and the
constitution (`.specify/memory/constitution.md`) governs all of it.

The items carry no dates. An item that is picked up starts with a brainstorm, where its intent, its size and its open
questions are settled; [CONTRIBUTING](../CONTRIBUTING.md#starting-a-feature) says what follows from it. Accounts come
first, because every record of the other items belongs to a user.

## Accounts and settings

Invite-only accounts with server-side sessions, administrators named by the configuration, settings of the instance and
of each user, and encryption of stored credentials. This is the base of principles IV and V of the constitution.

## Tab catalogue

The user's own tab files, and links to tabs elsewhere, with search and tags.

- Open: which file formats are read and shown, and which external catalogues may be searched under their terms.

## Theory and practice books

The user's own books and links to others, and where the user is in each.

- Open: which formats, and whether reading happens in the app.

## Backing tracks

The user's own audio files and links to tracks elsewhere, found by key, tempo and style.

- Open: playing in the browser, looping, changing the tempo.

## Guitar rig generator

From a wish in words, an AI proposes a rig (guitar, pedals, amplifier, settings) for the gear that the user has or for a
given modeller. The result is marked as generated and never passed off as an artist's documented setup (principle II).

- Open: which providers, which target formats, and the limit on what it may cost.

## Notes

The user's own notes, alone or attached to a tab, a book, a track or a rig.

## Export

All data of a user in documented, open formats, and the deletion of an account (principle III). Each item above adds its
part when it is built.
