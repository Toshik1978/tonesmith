# Architecture

How ToneSmith is built: what runs, how a request passes through it, where each part lives and why it
is made this way. What the service protects and what it does not is in [SECURITY](SECURITY.md).

## Overview

ToneSmith is one process that serves the web app and the API. Everything it has to keep is in PostgreSQL, so several
instances can share one database. The files of the [Library](LIBRARY.md) stay in folders of the server. It reads them,
and writes there only the files that users [add to songs](SONGS.md#add-a-file). Each instance needs the same folders
under the same paths.

```mermaid
flowchart LR
    browser["Browser"]
    scraper["Metrics scraper"]
    subgraph process["ToneSmith: one process"]
        public["Public listener"]
        spa["Web app, embedded files"]
        api["API"]
        metrics["Metrics listener"]
    end
    db[("PostgreSQL")]
    folders[("Folders of the Library")]

    access["Cloudflare Access, optional"]

    process -.->|"its keys"| access
    api -.->|"sign-in, optional"| idp["OpenID Connect providers"]
    browser -->|"HTTPS, through your proxy"| public
    public --> spa
    public --> api
    api --> db
    process -->|"reads, and adds files to songs"| folders
    scraper -->|"its own port"| metrics
```

The service does not terminate TLS; a reverse proxy in front of it does. [DEPLOYMENT](DEPLOYMENT.md) says how to run it.

## Start and stop

The service opens the database, applies the pending migrations, checks the encryption keys, starts the background jobs
and the metrics listener, and opens the public listener. Nothing is served before the schema is current. Instances that
start together take turns on the migrations under a PostgreSQL advisory lock, so each migration is applied once. A schema
that a newer version has migrated is refused.

The check of the keys keeps, in the table `key_checks`, a known value encrypted under each configured key. The start is
refused when a key does not decrypt the value of its ID, or when a stored secret uses a key that is not configured. Only
a start that passes stores the value of a new key, and of instances that start together the first to store it wins
([Encryption keys](ENCRYPTION-KEYS.md)).
A start that fails later stops what it had started.

On a stop, both listeners, the uploads of files and the background jobs stop at the same time, and the database
connections close after them. Uploads are ended at once, also one whose file is being stored but does not have its name
yet, and the unfinished files are removed. Running requests and jobs get `SHUTDOWN_TIMEOUT` to finish. Jobs that still
run 5 seconds before it ends (halfway, when the timeout is under 10 seconds) are cancelled, so that they can return in
time; what still runs at the end is abandoned.

## Background jobs

`internal/jobs` runs the work that no request waits for, on the River queue, which keeps it in PostgreSQL: a job survives
a restart, a failed one is retried, and of several instances one does it.

| Job | When | What it does |
|---|---|---|
| `cleanup_expired` | At start and every hour | Removes what has expired: sessions past their idle or absolute expiry, one-time links, sign-in flows, sign-ins that wait for a code and passkey ceremonies past theirs, sign-in throttle rows 15 minutes after both their window began and their block ended, marks of refusals whose period has ended, and security events older than 180 days. |
| `read_libraries` | At start and every hour | Enqueues a `read_library` for each connected library that has none waiting or running. |
| `read_library` | Enqueued by `read_libraries`, when a library is connected, when a Calibre library gets another tag or audience, and when an administrator asks for it | Compares the folder with what is stored and files new, changed, gone and returned files; one that was renamed or moved is recognised by its content and keeps its entry, and a decision goes with its folder. It files by the decisions of the user and else by the layout, in one transaction. Then reads what tabs, tracks, e-books and PDFs say about themselves, each stored by itself, so that the next reading goes on where one was stopped. A folder that cannot be reached is a result, not a failure. Of a Calibre library it takes the books with a tag from the database of Calibre instead, and only when that has changed. At the end it joins equal books in different libraries of the owner. |
| `reencrypt_secrets` | At a start that finds secrets under a key other than the primary one | Encrypts them under the primary key ([Encryption keys](ENCRYPTION-KEYS.md#rotating-a-key)). |

A run of the cleanup removes each kind by itself, so a failure for one does not keep the others. It then fails as a
whole and is tried up to five times; after that the next hour's run does the work. An attempt of a job is cancelled
after one minute unless its worker sets another limit; the reading of a library has 30 minutes. A job that a stop
abandons stays `running` until River rescues it, about an hour later; until then a new start does not run the cleanup, or
read that library, at once.

## A request

A request to the public listener passes these steps in this order:

1. It gets a correlation ID, which its log entries and its answer carry.
2. The security headers are set on the answer.
3. A panic further in becomes an error answer instead of a dropped connection.
4. The request is counted and timed.
5. A request for another host than the one of `PUBLIC_URL` is refused, except the health probes under `/healthz/`.
6. A request with any method other than `GET`, `HEAD` and `OPTIONS` is refused when it comes from another site.
   [SECURITY](SECURITY.md#cross-site-requests) says what both rules leave open.
7. With Cloudflare Access as the login, a request without its valid token, or of a person who may not use the instance,
   is refused, except the two health probes. Otherwise this step does nothing.
8. The size of the body is limited: to 20 MB for the two operations that take a file or a part of one, and else to 1 MiB.
9. The router picks an operation of the API, or else the web app. An unknown path under `/api/` or `/auth/` is an error,
   not a page. A path outside the API whose last segment has a file extension, such as a missing image, is an error too:
   it gets a 404 problem, not the web app's HTML.
10. For an operation, the request is checked against the OpenAPI document, but for the content of a file.
11. The access class of the operation is checked. Every operation has one, and an operation without one is not served.
    Unless the operation is public, the session of the request is checked, its use is recorded, and the status of the
    account and its administrator rights are read, afresh for each request. An operation for users is refused without a
    session, one for administrators also to anybody else, and a change, or the download of the user's data, that names
    in `ToneSmith-Expected-User` another user than the signed-in one is refused before anything happens. With Cloudflare
    Access as the login the user is the one of step 7, and an operation of the built-in login is refused.
12. The handler of the area answers.

A file of a library is the one answer that may take longer than the write timeout of a minute: each part that is read
from the disk gives the client that minute again, so a long video arrives, and a client that stopped reading is dropped.
It replaces the Content-Security-Policy and `Cache-Control` of step 2 with [its own](SECURITY.md#headers), and so does
the cover of a book.

A file, or a part of one, is the one body that may take longer than the read timeout of 30 seconds, which begins again
with each read. Nothing of it is read before its operation takes it, so nothing is for a request without a session. A
file that is added to a song comes in parts, each a request ([API](API.md#adding-a-file-to-a-song)). The song, its
library, the name and the size are checked when the upload starts, and nothing is locked while the file comes in. What
is known of an upload is in the memory of the service (`internal/songs/uploads.go`), and the parts are written into the
unfinished file in the library as they come. The minute for the answer to the last part begins when the file is stored.
A file of which only title and artist are asked is held in memory while it comes in and is read, four at a time, whoever
asks, and nothing of it is kept.

Steps 1 to 8 apply to the web app as well as to the API. A refusal at a later step still has the correlation ID and the
security headers.

Each area of the API is a handler type of its own in `internal/httpapi`, embedded in `server`, and holds only the
services that its operations use. An operation of the document that no area handles fails the build. The access classes
are in `internal/httpapi/access.go`; a test holds them to the document.

## Generated code

Three sources are written by hand, and code is generated from them:

| Source | Generated | Used by |
|---|---|---|
| `api/openapi.yaml` | `internal/httpapi/gen` | The server: the router, the types and the interface the handlers implement. |
| `api/openapi.yaml` | `web/src/api/schema.d.ts` | The web app: the types of its API client. |
| `internal/store/migrations` and `internal/store/queries` | `internal/store/dbq` | The packages that read and write the database. |
| The interface `ReadinessChecker` of `internal/httpapi` | `internal/httpapi/httpapimock` | The tests of the API: a mock by `go tool mockgen` (go.uber.org/mock). |
| The interface `KeyReferences` of `internal/secrets` | `internal/secrets/secretsmock` | The tests of the check of the keys: a mock by the same tool. |

The generated code is committed. `task generate` writes it again, and `task generate:check`, which is part of `task
check`, fails when it is out of date. [API](API.md) says how to change the API.

## Database access

`internal/store` holds the migrations, the queries and the helpers for transactions. The domain packages use the
database through it and do not know the PostgreSQL driver; a lint rule refuses the import. The exceptions are
`internal/app`, which opens the connection pool, `internal/jobs`, which hands the pool to the job queue, and the test
code.

A transaction that PostgreSQL ends because of a conflict with another one, a deadlock or a serialization failure, is
repeated a bounded number of times. So the function you give to `InTx` or `InSnapshot` may run more than once: it must
not change anything outside the transaction that it may not change twice. When it stores a reference to a user who was
deleted meanwhile, the error is `store.ErrUserGone`.

## The web app

The web app is a single-page application in `web/`. Its build is embedded in the binary, so one image holds both the app
and the API it was built for. It uses only the API of `api/openapi.yaml`, on its own origin.
The rules are in the server; the app shows what the server decided. It loads nothing from other sites: its font, Libre
Franklin, is a file of the build, which the instance serves. It keeps little in the browser's storage: the chosen theme
and, in the tab's session storage, the message to show after a reload for another account and, for the way through an
identity provider, the page to return to, the provider that was being linked and that a join was started.

Every page but the sign-in page and the page of a one-time link (`/link`) needs a signed-in user; the app asks the
server who that is (`GET /api/v1/me`), sends a signed-out visitor to sign in and afterwards back to the page asked for,
if it is a page of the app. A request that changes something, and the download of the user's data, names the user the
page was loaded for. When the server answers that another one is signed in by then, the page is reloaded and says so.
When it answers that the session has ended, the page says so and leads to the sign-in page. With Cloudflare Access as
the login there is no sign-in page: a notice above the page says that the access ended, and the page stays. The menu in
the top bar shows whose account is signed in and signs out. It leads to the settings, where everybody has the pages of
their account and their list of search sites; the pages of administration the app opens to administrators only.

The pages are in `web/src/pages`, and `web/src/router.ts` lists their routes. `/` is the page of the songs. Its search
asks for songs and for entries of the Library side by side (`GET /api/v1/songs`, `GET /api/v1/library/entries`), and the
page leaves out the entries that belong to a song that it shows, as the server names the songs of each entry.
`/songs/:id` is the page of one song, with everything that the server lists for it. Both offer the search sites of the
user as links: the page puts the words into their addresses (`components/songs/addresses.ts`), and nothing but the press
of the user leads to a site. A file that the user adds goes through the same API client as every request, but is sent by
`XMLHttpRequest` (`api/upload.ts`), as `fetch` does not tell how much of it has gone out. It goes in parts, and after a
lost connection on with what the server does not have (`api/fileUpload.ts`). A link of the user and a search site become
links of the page only when their address is one of the web. `/library` is the Library; the words of both searches are
in the address of the page. `/library/entries/:id` is the page of one entry, which the results link to. The start page,
the page of a song, the Library and the page of an entry play audio and video in one player
(`composables/useFilePlayer.ts`) with the controls of the browser, which asks the server for the parts of a file that it
needs; the server says of each file whether it plays, opens or is downloaded. `/library/to-sort` lists what could not be
filed and what was decided about it; the same dialog (`components/library/SortDialog.vue`) decides on the page of an
entry. A route that carries a `section` (a label and an icon) is a section of the app, together with its child routes,
and one navigation, `SectionNav.vue`, lists the sections that the routes declare: in the top bar, or in a narrow window
at the bottom. The look is made of the colour, font and shape tokens of `web/src/style.css` and of class recipes in
`web/src/components/ui`, which go on native elements; the shared components are in `web/src/components`.
[DESIGN](DESIGN.md) has the rules.

The token of a link is in the fragment of its address, which a browser sends to no server. The page takes it out of the
address bar and the history entry as soon as it has read it, keeps it in memory and sends it only in the body of its
requests.

Files whose names change with their content are cached for a long time, and everything else is checked again on each
visit, so an upgrade reaches the browser with the next page load.

A path that is no file of the build gets the app's entry document, so a reload of any page of the app works, unless its
last segment has a file extension. The app's own paths have no extension.

The files of `web/public` (the icons, the web manifest and `theme.js`) land in the root of the build. The service names
the media type of each of them itself: the released image has no system table of media types, and a machine that has one
may use another name for an icon or a script.

## Testing seams

- **Time and randomness** come from `internal/clock`. The code takes a clock and a source of random bytes instead of
  asking the system, and the tests give it fakes.
- **The database** is a real PostgreSQL. The tests run on databases of their own, copied from a migrated template.
- **Cloudflare Access** is `internal/testutil/fakeaccess` in the tests: a team with keys of its own, which signs tokens
  and answers the real verifier through its transport.
- **The interfaces that a package owns** have mocks generated with `go.uber.org/mock` in a package beside it, such as
  `internal/httpapi/httpapimock` (`task generate:mocks`). An integration gets such an interface in the domain, and its
  adapter is tested against recorded answers ([Development](DEVELOPMENT.md#test-doubles)).
- **The HTTP contract** is checked by the client of the API tests (`internal/testutil/contract.go`): it compares each
  request and each answer with the OpenAPI document.
- **Secrets** that the API tests use are remembered, and the run fails when one of them turns up in a log entry or in an
  answer that is not meant to carry it (`internal/testutil/leakaudit.go`). The check of the contract finds them by
  itself in the cookies, the named fields and the named query parameters of requests, and in the answers that the document
  says show one once. Such an answer without its secret where the document puts it fails the test.
- **The web app** takes its API client by injection, so a component test can answer its requests. The end-to-end tests
  run the built service in a browser.

## Packages

| Path | What it holds |
|---|---|
| `cmd/tonesmith` | The command line: `serve`, `migrate`, `healthcheck`, `version`, `admin setup-link`, `admin reset-link`, `admin remove-authenticator` and `admin enable-password-sign-in`. |
| `internal/accounts` | The accounts, who is an administrator, and the one-time links that create or recover them: the setup link of an administrator, invites, and reset links; what administrators do to accounts, the removal of a lost authenticator app among them; what users change about their account: its name, and its deletion; the account of a person whom a login in front of the service let in. |
| `internal/app` | The wiring: starts and stops the parts of the service. |
| `internal/auth` | The rules for new passwords; the hashing and checking of passwords, only so many at once; server-side sessions, their cookie and signing out; the throttling of failed sign-ins; signing in with a password; what users do to their own account: changing the password, listing and ending their sessions, and confirming who they are before a sensitive action; authenticator apps, their codes and recovery codes; what counts as a way to sign in, and removing the password while another remains; the step of the code that follows a right password or a reset link of an account with such an app. |
| `internal/buildinfo` | The version, commit and time of the build. |
| `internal/cfaccess` | The check of the token of Cloudflare Access, with the keys of the team, which it fetches and keeps. |
| `internal/clock` | Time and randomness, with fakes for the tests. |
| `internal/config` | The settings from the environment. |
| `internal/export` | The archive of what the service stores about one user ([DATA-EXPORT.md](DATA-EXPORT.md)). |
| `internal/httpapi` | The handlers of the API, the middleware and the delivery of the web app. |
| `internal/jobs` | The runner of background jobs, on the River queue in PostgreSQL, its jobs and its metrics. |
| `internal/keyset` | The cursors of the lists that are read page by page. |
| `internal/library` | The libraries: the folders of the server that administrators connect, the reading that files what is in them, the search over what a user may see, an entry with its files, the opening of a file for those who may see it, the cover of a book, which is read from its file each time, the paper books that users add by hand, their corrections of entries, and what waits to be sorted with their decisions about folders and files. A decision, and a change of who sees a library, file the known files anew by the same rules as a reading, without the disk. Below it, `scan` walks a folder, identifies its files and recognises renamed ones, and its `write.go` is the only code that writes into a connected folder: it adds a new file under a name that is free, and changes nothing that is there; `layout` tells from their paths and the decisions what they belong to, and `facts` reads what a file says about itself, e-books and PDFs one at a time in the process, with the module `ebook`. The database of a Calibre library is asked in `calibre.go` alone, with a package of the same module, and `shelving.go` makes the entries agree with it. What names an entry is decided in one place, `naming.go`, after every change of its files; a book of Calibre has the names that Calibre gives it. `join.go` joins equal books of two libraries by decisions like those of a user. `add.go` adds a file for a song: once it is in the folder, it is filed as a reading does it. `songfolder.go` finds that folder, below Songs or where a user sorted songs, and refuses the file when it would be of another song everywhere. `preview.go` tells which songs a decision would make, without making it, and `folder.go` what is in a folder and what each part counts as. |
| `internal/names` | The rules for a name that a person types, such as a display name or the name of a passkey, and for any other text, such as the title of a book or a song. |
| `internal/observability` | Logs, correlation IDs and metrics. |
| `internal/oidc` | Sign-in through an OpenID Connect provider: discovery, the authorization URL, the exchange of a code and the check of the ID token. Also the providers that administrators manage, with their client secrets, and what keeps a provider that somebody needs to sign in from being disabled or deleted. Also the flows that sign a person in through a provider, link an identity to their account or let an invitee join, and the unlinking of identities. |
| `internal/passkey` | The passkeys of the users: adding, listing, renaming and removing them, and signing in with one. |
| `internal/secrets` | Encryption of secret values with the configured keys, and the check of the keys at start. |
| `internal/securitylog` | Records the security events, in the transaction of the change they describe, and lists them page by page for administrators. |
| `internal/settings` | Declares the settings of the instance and of users, checks their values, and stores them. |
| `internal/songs` | The songs of the users: what each has for a song, in one place, and the sites where each searches. Before songs are read, `Follow` makes them those of the files that the user may see and that lie below the folder Songs, or below one that was sorted as songs by artist or as one song; the nearest decision counts, also below Songs. `PlacesOfSongs` of `internal/library` alone says which song a file is of, by its path, with the artist that the first tab says in a folder that is one song. What tabs say of a song is only the name that it shows (`layout.TabNames`, which the preview of a decision asks, too). `Follow` compares without a lock and writes only a difference, under a lock for that user, which what the user changes takes, too. The search takes words as the Library does, whose known words include those of the own songs, and the Library describes the entries of a song by their IDs. It also writes the files that a user adds to a song, which come in parts (`uploads.go`) and are attached in the transaction that files them. Whoever needs several locks takes them in one order: the library, the songs of the user, entries, their attachments. Below it, `follow` is that comparison, which is given the places, and reads and stores nothing. |
| `internal/store` | Migrations, queries and transactions: the only place with SQL. |
| `internal/testutil` | Helpers of the tests: databases, made-up e-books and Calibre libraries, the contract check, captured logs, an OpenID provider, a team of Cloudflare Access. |
| `web` | The web app, and the Go file that embeds its build. |

A feature adds a domain package of its own under `internal/`, which knows neither HTTP nor the PostgreSQL driver, and
adapters for the external systems it uses in packages of their own.

## Decisions

These decisions apply to every feature of the [roadmap](ROADMAP.md).

- **One Go binary, without cgo.** A static binary needs no shell, package manager or libraries in its image, which
  leaves less to patch and to attack.
- **PostgreSQL only.** There is one thing to run and to back up, and instances need no other way to agree with each
  other. Queries are written in SQL and checked when code is generated from them, and there is no object mapper.
- **The API document comes first.** Server and web app are generated from or typed by the same document, so they cannot
  drift apart without a failing check.
- **A web app without a server of its own.** It is a Vue application inside the binary, on the same origin as the API.
  That needs no second deployment and no access from other origins.
- **One image plus configuration.** The operator brings PostgreSQL. The Compose file in the repository is for
  development and tests only.
- **One set of commands.** The checks and builds are targets of the Taskfile, and CI runs the same checks, so you see a
  failure before CI does. Releases follow semantic versioning, and the changelog is made from the commit messages.
- **Users will trust the operator.** The system is to protect users from each other, from outsiders, and from a leaked
  database, not from whoever runs it. People are invited; there is no open sign-up.
- **One look for the web app.** Neutral with one accent colour for actions, a colour for each kind of material, a light
  and a dark theme, and everything works at the width of a phone. The styles are recipes in the repository,
  restyled from those of shadcn-vue. There is no component kit: the one that was tried needs injected styles and
  requests to another site, which the strict Content-Security-Policy blocks. Reka UI gives the behaviour once a component
  needs it. [DESIGN.md](DESIGN.md) has the details.
