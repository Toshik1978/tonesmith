<img src="assets/logo.svg" alt="" width="96" height="96">

# Documentation

Each document covers one topic; start with [DEPLOYMENT.md](DEPLOYMENT.md) to run an instance and with
[DEVELOPMENT.md](DEVELOPMENT.md) to change the code.

| Document | For whom | What it answers |
|---|---|---|
| [CONFIGURATION](CONFIGURATION.md) | Operators | Which settings the service reads, with their defaults and limits, and how a secret is given from a file. |
| [DEPLOYMENT](DEPLOYMENT.md) | Operators | What an instance needs, how to run, back up, restore, stop and upgrade it, what its exit codes mean and when to run `migrate` as a separate step. |
| [AUTHENTICATION](AUTHENTICATION.md) | Operators and users | How accounts are made and managed, how people sign in with a password, a passkey or an identity provider, how long a session lasts, what failed sign-ins cost and how Cloudflare Access replaces the login. |
| [LIBRARY](LIBRARY.md) | Operators and users | How to lay out the folders with tabs, books and tracks, connect them, sort what does not fit and share a library, and who is responsible for that. |
| [SONGS](SONGS.md) | Operators and users | How songs come from the folders, how to find one, keep links and search sites, put songs together, and add files from any device. |
| [ENCRYPTION-KEYS](ENCRYPTION-KEYS.md) | Operators | The keys that protect stored secrets: their format, the checks at start, how to replace one and what to do when one is lost. |
| [DATA-EXPORT](DATA-EXPORT.md) | Users and developers | What the archive of a user's data holds, file by file. |
| [OBSERVABILITY](OBSERVABILITY.md) | Operators | How to tell whether an instance is healthy: probes, metrics and logs. |
| [SECURITY](SECURITY.md) | Operators and users | What the service protects and how, what it does not cover, and what the operator must do. |
| [THREAT-MODEL](THREAT-MODEL.md) | Developers and reviewers | Who can attack the service, which rules must hold and where the code enforces them, and which findings are wanted. |
| [TROUBLESHOOTING](TROUBLESHOOTING.md) | Operators | What to do when an instance does not behave. |
| [API](API.md) | API users and developers | How a program talks to the service, what its errors look like and how the API is changed. |
| [ARCHITECTURE](ARCHITECTURE.md) | Developers | What runs, how a request passes through it, where each part lives and why. |
| [DEVELOPMENT](DEVELOPMENT.md) | Developers | How the development environment and the tests work, and what to edit for a change. |
| [DESIGN](DESIGN.md) | Developers | How the web app looks and behaves, and how a new page is made to match. |
| [RELEASING](RELEASING.md) | Maintainers | How a version is published. |
| [ROADMAP](ROADMAP.md) | Everybody | What is left to build. |
