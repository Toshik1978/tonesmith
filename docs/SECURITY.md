# Security

What ToneSmith protects, how, and what it does not protect. It is written for the people who decide whether to trust an
instance.

To report a vulnerability, see the [security policy](../SECURITY.md).

## Trust model

Only people with an account use an instance: an administrator is named by the configuration, everybody else is invited
by one, or named in `EXTERNAL_AUTH_USERS` when Cloudflare Access is the login ([Authentication](AUTHENTICATION.md)). The
files of the web app, the health and the version are open to whoever can reach the instance; its start page asks for a
sign-in. With [Cloudflare Access as the login](#cloudflare-access-as-the-login) only the health is.

The model is in the constitution (`.specify/memory/constitution.md`, principles II, IV and V): users trust the operator,
and the service protects users from each other, from outsiders, and stored credentials from a leaked copy of the
database. This document describes the protections that exist today.

### What an administrator can reach

Of another user, an administrator is shown the data of the account, and of each [library](LIBRARY.md) its name, folder,
state and number of files, but no name or content of a file. Of a Calibre library they are also shown its tags, each
with the number of its books. Of the [songs](SONGS.md), links and search sites of a user they are shown nothing. The app
does not let them open or share the library of another user. An administrator who wants to see what is in it can still
get there:

- They disconnect the library and connect its folder anew, for themselves or for everyone. The user loses the entries
  with their corrections; the files are the same.
- They issue a reset link for the account, open it themselves and choose a password, after removing the authenticator app
  if there is one. They are then signed in as that user and reach everything the user has, corrections included. The
  user's old password no longer works. No reset link is issued while password sign-in is off, which an administrator
  can turn on again, or while Cloudflare Access is the login.
- They sign in as the user at an identity provider that the user has linked, if they run that provider themselves.

So your data is private from other users, but you have to trust the administrators of your instance as you trust its
operator.

Everything in a library that an administrator shares is open to every user of the instance. The administrator confirms
the right to share it, which is recorded and not checked.

## Passwords, sessions and links

- A password has 12 to 256 characters, is not one of the most common ones and is stored only as an argon2id hash. Only
  so many are checked at once (`PASSWORD_CHECKS`), so that a flood of sign-ins cannot take all the memory.
- A failed sign-in does not tell whether the address has an account. After 5 failures for one address, or 50 from one
  client address, within 15 minutes, further attempts are refused unchecked for a while. A browser in which the account
  was signed in before has its own count of 5, so that whoever knows an address cannot keep its owner out there
  ([Trusted proxies](CONFIGURATION.md#trusted-proxies) says what the second limit needs).
- A user can protect the password with an authenticator app ([Authentication](AUTHENTICATION.md#authenticator-app)).
  The password then gives no session by itself, only a sign-in that waits 10 minutes for a code, and a wrong code counts
  like a wrong password. The key of the app is stored encrypted with `ENCRYPTION_KEYS`; of the ten recovery codes, each
  usable once, the database keeps only the SHA-256.
- A session is a random token in a cookie that scripts cannot read. The database keeps only its SHA-256. It ends after
  the idle or the absolute timeout, at sign-out and when the account is disabled.
- A setup link works once, for 24 hours, an invite once, for `INVITE_TTL`, a password-reset link once, for
  `RESET_LINK_TTL`. An invite or reset link also ends when the administrator who issued it is disabled, deleted or no
  longer in `ADMIN_EMAILS`, signs out everywhere, is signed out by another administrator, or changes or removes their
  password. A change or the removal of a password ends the open reset link of its user too. The database keeps only the SHA-256 of their tokens.
- Of a passkey the database keeps the public key only. An identity of a provider is found by issuer and subject, never by
  its email address, and signs in only the account it was linked to. The client secrets of providers are stored encrypted
  with `ENCRYPTION_KEYS` and are never shown.

## Cross-site requests

The service answers only requests for the host of `PUBLIC_URL`, with its port when it names one. Any other `Host`, such
as an address of the listener or another name that leads to it, gets `421` with the code `misdirected_request`, and
nothing is done. Otherwise a page of another site could point a name of its own at the address of the instance (DNS
rebinding): to the browser that page and the instance would then be one origin, and the rule below would let its
requests through. The health probes under `/healthz/` are the exception: an orchestrator asks them at the address of the
listener, and their answers give nothing away. A reverse proxy must therefore pass on the host the browser asked for
([DEPLOYMENT](DEPLOYMENT.md#reverse-proxy)).

A request with any method other than `GET`, `HEAD` and `OPTIONS` must come from the instance's own pages, or from no
page at all. Go's `http.CrossOriginProtection` decides it, with the origin of `PUBLIC_URL` as the one origin it trusts.
The browser tells in `Sec-Fetch-Site` where a request comes from: `same-origin`, or `none` for a request the user
started, passes, and any other value is refused. A browser that does not send that header sends `Origin`, which must
name the host of the request or be the origin of `PUBLIC_URL`. A request with neither header passes: it does not come
from a browser, and a program can send whatever it likes anyway. The body of such a request must be JSON, or
`application/octet-stream` for the two operations that take content of a file: the one for a part of a file that is added
to a song, and the one that tells what a file says about its title and artist. A plain form on another site can send
neither. A request body is limited to 1 MiB, and to 20 MB for these two, and no other site is allowed to read an answer
of the API.

Requests with `GET` are not checked, so an operation with `GET` must not change anything. The service only keeps its own
notes then, such as when a song was opened, and brings the songs in line with the files in the folders. The two steps of
a sign-in at an identity provider are `GET`s that do, because the browser navigates to them, and each has a rule of its
own:

- A link of an identity and a join with an invite start only when the browser says that a page of the instance sent it
  (`Sec-Fetch-Site: same-origin`). A sign-in may start from anywhere, and changes nothing in a browser that is signed in.
- The provider sends the browser back from another site. The service finishes only a sign-in whose `state` the same
  browser holds in a cookie set at the start, so that nobody can sign another person's browser in to their own account.

The browser is sent only to the authorization endpoint of a configured provider or to fixed pages of the instance.

## Cloudflare Access as the login

With [`EXTERNAL_AUTH`](AUTHENTICATION.md#cloudflare-access-as-the-login) the instance has no login of its own, and the
sections above about passwords, sessions and links and about the sign-in at an identity provider do not apply. You trust
Cloudflare and the identity provider that you use there: whoever controls one of them can sign in as any user, and an
email address is all that names a user.

- The token of Access is checked on every request, before anything else of the app is reached: an RS256 signature by a
  key of your team, the issuer, the audience, the expiry and that it belongs to a person. The keys are fetched from
  Cloudflare over HTTPS and kept for up to a day while it cannot be reached; without a key, everybody is refused.
- The email address must be in `EXTERNAL_AUTH_USERS`, compared without regard to the case of the letters A to Z only, so
  that no look-alike letter passes for another.
- A disabled account is refused from the next request on. A person who is removed in Access keeps the token they have
  until it expires, unless you revoke their session there; removing them from `EXTERNAL_AUTH_USERS` and restarting works
  at once.
- The rules about the host and about [cross-site requests](#cross-site-requests) stay in force. They matter here,
  because Access signs a request by a cookie of the browser.
- Whoever takes over an open browser can delete the account without a password, because there is none to ask for.

## Headers

Every page and file of the web app and every answer of the API carries these headers:

| Header | What for |
|---|---|
| `Content-Security-Policy` | The page loads scripts, styles and data only from the instance itself, runs no inline script, and cannot be framed. Images may also be embedded in the styles. A file of a library has a policy of its own, see below. |
| `X-Content-Type-Options` | The browser does not guess another type for a file. |
| `X-Frame-Options` | No site can put the app in a frame, also in browsers that do not know the policy above. |
| `Referrer-Policy` | Addresses of the app are not sent to other sites. |
| `Cross-Origin-Opener-Policy` | A page of another site that opens the app, or is opened by it, gets no hold on its window. |
| `Cross-Origin-Resource-Policy` | Other sites cannot embed files or answers of the instance. |
| `Strict-Transport-Security` | The browser uses only HTTPS for this host for a year. It is sent only when `PUBLIC_URL` is HTTPS, `DEV` is off and `HSTS` is not `false`. |
| `Cache-Control` | Answers of the API (`/api/`) and of the sign-in at a provider (`/auth/`) carry `no-store`, so a shared cache never keeps one user's data to give to another. The files of a library and the covers of its books carry `private, no-cache`: only the browser of the user keeps them, and it asks again before each use. The files of the web app carry their own caching. |

A file of a library can hold anything, also a page with a script. PDF, and audio and video of the types that browsers
commonly play, are shown in the browser; the type goes by the ending of the name, never by the content. Every other file
is only downloaded, as `application/octet-stream`. Each is sent with the policy
`default-src 'none'; media-src 'self'; frame-ancestors 'none'`, under which it runs no script in the origin of the app.
It may load only audio and video of the instance, which a browser needs to play such a file at its own address.

The cover of a book is an image from a file of a library, and is sent with the same policy. Its type goes by its first
bytes, whatever its name or the book says: JPEG, PNG, GIF and WebP are shown, anything else, such as SVG or a page, is
answered as no cover.

## Songs, links and search sites

- A song belongs to one user, with its notes and links. To anybody else it is as one that does not exist. So are the
  search sites.
- Only `http` and `https` addresses with a host and without a user name are taken for links and search sites, so that
  none runs a script in the app or hides where it leads. What is searched for is encoded and never decides which site is
  opened.
- They open in a new tab that has no hold on the app, and the other site is not told from where. The service itself
  never contacts them.

## Adding files

Where an administrator [allowed it](LIBRARY.md#allow-adding-files), the user of a library can [add files to
songs](SONGS.md#add-a-file). It is off until then, and these rules hold:

- **Who**: only the user of the library, and only while it is a folder of that one user. It ends when the library is
  shared or goes to somebody else. When it was allowed and when it ended is in the security events.
- **Where**: only in the connected folder. Every step on the way is opened within it, and a link in the place of a
  folder is refused, also when another program puts it there meanwhile.
- **What**: only new tabs, tracks, videos and documents, by the ending of the name. The names of files and folders are
  made safe: no part of one leads to another folder.
- **Nothing is overwritten.** A name that is taken gives the new file another one, also when another program takes it at
  that moment. ToneSmith deletes only its own unfinished files and the empty folders that it made for them.
- **No half file**: a file gets its name only when it is complete. Until then it is called `.tonesmith-<id>.part`. Only
  the user who began to add it can send more of it or stop it. It is removed when that user stops, when nothing came for
  15 minutes, and when the service stops.
- **How much**: 500 MB for each file, which comes in parts of at most 20 MB and goes to the disk as they come in. A user
  can have 10 unfinished files at a time. To propose title and artist, up to 20 MB
  are held in memory, for at most four files at once. How many files a user adds is not limited.

An added file is as untrusted as any other in a library, and is [delivered in the same way](#headers).

## Records

Passwords, tokens and secrets are not written to the log or into error messages, and the address of the database is
never shown. Nor does the log have the names of files, the titles and artists of songs, or the addresses of links and
search sites. The tests fail when one of the secrets they use turns up in the log or in an answer that should not have
it. [OBSERVABILITY](OBSERVABILITY.md#logs) describes the log.

## What is not covered

- There is no limit on how often somebody asks, other than the one on failed sign-ins and the one on how many sign-ins
  with a passkey or through an identity provider one client address has in progress.
- Somebody on the same network as others, behind one client address, can use up what that address may fail or start, and
  so keep the others there from signing in with a password for a time. No account or data is reached.
- Signed-in users are trusted not to load the service on purpose. Nor is there a limit on what one adds in total:
  whoever may add files can fill the disk.
- A PDF or e-book in a connected folder that was made to do harm can take a lot of memory, about 2.3 GB by estimate,
  while the service reads its title or its cover. Only one is read at a time. After a minute no more of the file is read, but the work
  on what was read by then can take longer. The service can still be stopped by a memory limit that is smaller. So
  connect only folders into which nobody puts files that you would not trust, and allow adding files only for users whose
  files you trust.
- The database of a connected Calibre library that was made to do harm can take many gigabytes of memory within seconds,
  whatever its size, and so crash the service or slow the server down. Neither the limit of one minute nor its size
  prevents that. So connect a Calibre library only when you trust everyone who can write to its folder. This holds from
  the moment an administrator chooses the folder, as its tags are read then.
- Changes that need a recent sign-in trust the identity provider for it. The service asks every provider to have the
  user sign in again when their sign-in there is older than a minute, and goes by the time that the provider reports
  (`auth_time`). A provider that ignores the request and reports no time makes every sign-in through it count as recent,
  also one that it answered from its own session without asking the user anything.
- The database is not encrypted, and neither are your backups.
- The service does not terminate TLS. Between your proxy and the service, traffic is not encrypted.

Who is expected to attack, and which rules hold against them, is in the [threat model](THREAT-MODEL.md).

## What the operator must do

- List your reverse proxy in `TRUSTED_PROXIES`.
- Serve the instance over HTTPS, and keep the port of the service reachable only for the proxy, also with Cloudflare
  Access as the login.
- Do not publish the metrics port. It has no authentication.
- Use an encrypted connection to the database when it is not on a trusted network.
- Make backups of the database, and protect them like the database.
- Keep a copy of the [encryption keys](ENCRYPTION-KEYS.md) apart from those backups.
- Mount the folders of the Library read-only, but for those to which files may be added, and open only those that
  ToneSmith is meant to read ([DEPLOYMENT](DEPLOYMENT.md#folders-for-the-library)).
- Keep `DEV` off. It allows an instance without HTTPS.
- Upgrade: only the latest release gets fixes.
