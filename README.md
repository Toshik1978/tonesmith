[![CI](https://github.com/Toshik1978/tonesmith/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Toshik1978/tonesmith/actions/workflows/ci.yml)
![Go tests](https://img.shields.io/endpoint?url=https://gist.githubusercontent.com/Toshik1978/0f83011ed43e637d7ea926be14a81cb8/raw/go-tests.json&maxAge=180)
![Go coverage](https://img.shields.io/endpoint?url=https://gist.githubusercontent.com/Toshik1978/0f83011ed43e637d7ea926be14a81cb8/raw/go-coverage.json&maxAge=180)
![web tests](https://img.shields.io/endpoint?url=https://gist.githubusercontent.com/Toshik1978/0f83011ed43e637d7ea926be14a81cb8/raw/web-tests.json&maxAge=180)
![web coverage](https://img.shields.io/endpoint?url=https://gist.githubusercontent.com/Toshik1978/0f83011ed43e637d7ea926be14a81cb8/raw/web-coverage.json&maxAge=180)

# ToneSmith

<p align="center">
  <img src="docs/assets/logo.svg" alt="ToneSmith logo" width="160" height="160">
</p>

ToneSmith is a self-hosted web app for guitar players who own more books, courses, tabs and backing tracks than they can
keep in their head. It finds them.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/song-dark.png">
    <img src="docs/assets/song-light.png" alt="The page of a song: two tabs, a track and a document that the user has, and a missing lesson with the sites to look for one" width="800">
  </picture>
</p>

## What it does today

- **Leads from a song to its tab.** [Songs](docs/SONGS.md) come by themselves from your folders. The page of a song has
  its tabs, tracks, lessons and links, says what is missing and opens the sites where you search for it.
- **Takes new files.** Add a tab to its song from your phone, and it lies in your own folder on the server, if an
  administrator [allowed that](docs/SONGS.md#who-may-allow-it).
- **Finds what you own.** One search over your books, courses, tabs, tracks and videos, by title, person, description or
  name of a file. It forgives typing errors in titles and names.
- **Reads your folders in place.** An administrator connects folders of the server or a Calibre library. ToneSmith never
  changes a file in them, and what does not fit the [layout](docs/LIBRARY.md#prepare-the-folders) waits to be sorted by
  hand.
- **Keeps together what belongs together.** A book has one page with its e-book, tracks and videos. A book that you own
  only on paper has one, too.
- **Plays and opens.** Tracks and videos play in the browser, PDFs open there, and every file can be downloaded.
- **Serves several people.** Your files are yours alone, unless an administrator
  [shares a library](docs/LIBRARY.md#share-a-library) with everyone. People join by invitation and
  [sign in](docs/AUTHENTICATION.md) with a password, a passkey or an identity provider.

[What an administrator can reach](docs/SECURITY.md#what-an-administrator-can-reach) says where that privacy ends.

## What comes next

Search inside books comes next, then settings for your own rig, proposed by an AI. The [roadmap](docs/ROADMAP.md) has
the details; it carries no dates.

## Running it

You need Docker and a PostgreSQL server of version 17 or newer. Releases will be published as
`ghcr.io/toshik1978/tonesmith:<version>`. There is none yet, so for now you build the image from a clone with
`task build:image`. [Deployment](docs/DEPLOYMENT.md) says how to run, back up and upgrade an instance, and
[Library](docs/LIBRARY.md) how to lay out your folders and connect them.

## Quick start for development

The tools of development come from [mise](https://mise.jdx.dev) (see
[CONTRIBUTING.md](CONTRIBUTING.md#prerequisites)); what you install yourself is mise, Docker and a
C compiler. Then, from a clone of the repository:

```sh
mise install # Go, Node, go-task and the other tools of .mise.toml
task setup   # Go modules, web dependencies, tool check, git hooks, .env
task dev     # PostgreSQL, the service and the web app with live reload
```

Open <http://localhost:5183>.

## Documentation

[docs/](docs/README.md) lists every document. Start with one of these:

- [Library](docs/LIBRARY.md): lay out, connect, sort and share your folders.
- [Songs](docs/SONGS.md): find a song, put it together and add files to it.
- [Deployment](docs/DEPLOYMENT.md) and [Configuration](docs/CONFIGURATION.md): run an instance.
- [Security](docs/SECURITY.md): what the service protects, and what it does not cover.
- [Architecture](docs/ARCHITECTURE.md) and [Development](docs/DEVELOPMENT.md): how it is built, and how to change it.

To report a vulnerability, follow [SECURITY.md](SECURITY.md) and not the public issues.

## Support

ToneSmith is a personal project that I work on alone, in my free time. You are welcome to use it, fork it and open
issues or pull requests, but I do not guarantee any support: an issue or a pull request may get a late answer, be closed
without one, or never be looked at. The software comes as it is, without warranty (see [LICENSE](LICENSE)).

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) has the prerequisites, every command, the commit conventions
and the test-first expectation. Changes to the project are listed in
[CHANGELOG.md](CHANGELOG.md).

## License

MIT, see [LICENSE](LICENSE). Third-party material is listed in [NOTICE](NOTICE).
