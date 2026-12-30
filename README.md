[![CI](https://github.com/Toshik1978/tonesmith/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Toshik1978/tonesmith/actions/workflows/ci.yml)
![Go tests](https://img.shields.io/endpoint?url=https://gist.githubusercontent.com/Toshik1978/0f83011ed43e637d7ea926be14a81cb8/raw/go-tests.json&maxAge=180)
![Go coverage](https://img.shields.io/endpoint?url=https://gist.githubusercontent.com/Toshik1978/0f83011ed43e637d7ea926be14a81cb8/raw/go-coverage.json&maxAge=180)
![web tests](https://img.shields.io/endpoint?url=https://gist.githubusercontent.com/Toshik1978/0f83011ed43e637d7ea926be14a81cb8/raw/web-tests.json&maxAge=180)
![web coverage](https://img.shields.io/endpoint?url=https://gist.githubusercontent.com/Toshik1978/0f83011ed43e637d7ea926be14a81cb8/raw/web-coverage.json&maxAge=180)

# ToneSmith

<p align="center">
  <img src="docs/assets/logo.svg" alt="ToneSmith logo" width="160" height="160">
</p>

ToneSmith is a self-hosted toolbox for guitar players: tab catalogues, theory and practice books, backing tracks, an AI
generator of guitar rigs, and your own notes, in one place that you run yourself.

## Status

The first of the features above is built: the [Library](docs/LIBRARY.md). An administrator connects folders of the
server, or a Calibre library, and ToneSmith only reads them. One search finds the books, courses, tabs, tracks and
videos in them by title, person, description or name of a file, and forgives a typing error in a title, a person or the
name of a file or folder. A book or course has one page with everything that belongs to it, and books on paper can be
added by hand. Tracks and videos play in the browser, PDFs open there, and every file can be downloaded. What could not
be filed by itself waits to be sorted, and an administrator can share a folder with everyone on the instance.

Songs, search inside books, the generator of guitar rigs and notes are not built yet; the [roadmap](docs/ROADMAP.md)
lists what is still to come.

The Library runs on a platform for all features: a Go service with its database migrations, health probes, metrics and
structured logs, an API described by OpenAPI and a web app with a light and a dark theme, and the accounts on it. The
administrator that the configuration names sets up their account with a setup link and invites others; there is no open
sign-up. People sign in with a password, a passkey or an identity provider they have linked, can protect the password
with an authenticator app, and under Settings see their sessions, download their data and delete their account.
Administrators manage accounts, invites and identity providers, can turn password sign-in off and read the security
events. An instance behind Cloudflare Access can leave the login to it.

What holds for all features is in the [constitution](.specify/memory/constitution.md). In short: your files stay private
to you, unless an administrator shares a [library](docs/LIBRARY.md#share-a-library) with everyone on the instance;
external catalogues are linked to and not copied; and what an AI made is marked as such.

## Support

ToneSmith is a personal project that I work on alone, in my free time. You are welcome to use it, fork it and open
issues or pull requests, but I do not guarantee any support: an issue or a pull request may get a late answer, be closed
without one, or never be looked at. The software comes as it is, without warranty (see [LICENSE](LICENSE)).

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

## Running it for real

Production is one container image plus configuration, pointed at a PostgreSQL server of
version 17 or newer. Releases are published as `ghcr.io/toshik1978/tonesmith:<version>`; there is none yet.
[docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) says how to run, back up and upgrade an instance.

## Documentation

The documents of [docs/](docs/README.md), one per topic:

| Document | What it covers |
|---|---|
| [Configuration](docs/CONFIGURATION.md) | Every setting with its default and limits, and secrets from files. |
| [Deployment](docs/DEPLOYMENT.md) | Running, backing up, stopping and upgrading an instance. |
| [Authentication](docs/AUTHENTICATION.md) | Accounts and how people sign in: passwords, passkeys, authenticator apps, identity providers, sessions, security events, and Cloudflare Access as the login. |
| [Library](docs/LIBRARY.md) | How to lay out, connect, sort and share folders with tabs, books and tracks. |
| [Encryption keys](docs/ENCRYPTION-KEYS.md) | The keys that protect stored secrets, how to rotate one and what to do when one is lost. |
| [Data export](docs/DATA-EXPORT.md) | What the archive of a user's data holds, file by file. |
| [Observability](docs/OBSERVABILITY.md) | Health endpoints, metrics, logs and correlation IDs. |
| [Security](docs/SECURITY.md) | What the service protects, what it does not cover, and what the operator must do. |
| [Threat model](docs/THREAT-MODEL.md) | Who can attack the service, which rules must hold and which findings are wanted. |
| [API](docs/API.md) | Using the API from a program, its errors, and changing it. |
| [Architecture](docs/ARCHITECTURE.md) | How the service is built, its packages and the decisions behind it. |
| [Troubleshooting](docs/TROUBLESHOOTING.md) | What to do when an instance does not start, is not ready or refuses requests. |
| [Development](docs/DEVELOPMENT.md) | How the development environment and the tests work, and what to edit for a change. |
| [Design](docs/DESIGN.md) | The look and behaviour of the web app, its components and patterns, and the checklist for a new page. |
| [Releasing](docs/RELEASING.md) | How a version is published and what the release workflow does. |
| [Roadmap](docs/ROADMAP.md) | What is left to build. |

To report a vulnerability, follow [SECURITY.md](SECURITY.md) and not the public issues.

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) has the prerequisites, every command, the commit conventions
and the test-first expectation. Changes to the project are listed in
[CHANGELOG.md](CHANGELOG.md).

## License

MIT, see [LICENSE](LICENSE). Third-party material is listed in [NOTICE](NOTICE).
