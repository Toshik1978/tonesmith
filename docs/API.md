# API

How a program talks to ToneSmith, and how the API is changed. The contract is the OpenAPI document
[`api/openapi.yaml`](../api/openapi.yaml): every operation, with its input and its answers, is there
and only there. The web app uses the same API.

## Requests

An operation needs a session unless the document says that it has no security. A sign-in (`POST /api/v1/auth/sign-in`,
or with a passkey `finishPasskeySignIn`) or a completed link sets the session cookie, which a program sends back with
its requests; the token is in no body. For
an account with an authenticator app, a sign-in or a reset link answers `200` with `{"next":"code"}` instead: there is
no session yet, only a cookie for the sign-in that waits for a code. The operation `finishSignInWithCode` takes that
cookie with the code and sets the session cookie. A request without a valid session is answered with `401` and the code
`unauthenticated`. A request that changes something may name the user it is meant for in the header
`ToneSmith-Expected-User`; when another user is signed in it is refused with
`409` and the code `other_user_signed_in`.

While [Cloudflare Access is the login](AUTHENTICATION.md#cloudflare-access-as-the-login) (`external_auth` of `Me`),
there is no session cookie: every request but the health probes needs the token of a person that Access adds in the
header `Cf-Access-Jwt-Assertion`. Without a valid one the answer is `401` with the code `external_sign_in_required`, for
a person who may not use the instance `403` with `no_access`, and while the service has no keys to check a token with
`503` with `external_sign_in_unavailable` and `Retry-After`. A browser that asks for a page gets a page instead of the
problem. The operations of the built-in login answer `409` with the code `external_sign_in`. When Access itself refuses
a request, the answer is its own and no problem document; the web app sends `X-Requested-With: XMLHttpRequest`, so that
this is a `401` and not a redirect to the login page.

Every request goes to the host of `PUBLIC_URL`; a request for another host, such as the address of the listener behind
the reverse proxy, is answered with `421` and the code `misdirected_request`. The health probes under `/healthz/` are
the exception.

A request with any method other than `GET`, `HEAD` and `OPTIONS` must not come from a page of another site. A browser
says where it comes from on its own, and a program sends neither `Sec-Fetch-Site` nor `Origin` and passes. A program
that sends one of them must send what a page of the instance would: `Sec-Fetch-Site: same-origin`, or `Origin` with the
origin of `PUBLIC_URL`; anything else is answered with `403` and the code `cross_site_request`.

A request body must be `application/json` and may have 1 MiB, and one with the answer of a passkey 64 KiB. The
exceptions are the two operations that take a file or a part of one: their body is the content itself, as
`application/octet-stream`, and may have 20 MB (20,000,000 bytes). `sendSongUploadPart` takes a part of a file that is
added to a song, and `readSongFileFacts` a file of which the service only tells what it says, before it is added. A
larger body is refused with `413` and the code `request_too_large`, one of another media type with `415` and the code
`unsupported_media_type`.

## Adding a file to a song

A file may have 500 MB and is sent in parts, so that no request is larger than a proxy lets through:

1. `startSongUpload` takes the library, the name and the size in bytes. It refuses what can be refused before the
   content is there, and answers with the `id` of the upload and `part_bytes`, the most that one part can have.
2. `sendSongUploadPart` takes the next part, with its `offset` in the file, and answers how much has been `received`.
   Send one part after the other. A file of up to `part_bytes` is one part.
3. The answer to the last part has the `song` with the file, or the problem that kept it from being added.

After a connection that broke, ask `getSongUpload` and go on at `received`: what arrived of a part is kept. An offset
that is not `received`, and a part that comes while another one is coming in, is `409` with the code `upload_offset`.
The broken request can count as such a part until the service notices the loss, for up to 30 seconds. An empty part tells
whether it still does, without sending content in vain.
When all has been received but there is no `song`, the file is being stored, or the last part broke off after its last
byte. Then send an empty part at the end of the file: it finishes the upload, or is `409` `upload_offset` while the file
is being stored, and you ask again a little later. The result, also a failure, can be asked for during 15 minutes.

`stopSongUpload` ends an upload and removes what came of the file, until the content is complete: then it is `409` with
the code `upload_finished`. An upload to which nothing is sent for 15 minutes ends in the same way. A user can have 10
that are not finished; one more is `409` `too_many`. An upload is known only to the instance of the service that started
it, and only until that stops: afterwards it is `404`, and the file is sent from the beginning.

## Errors

An error of an operation is a problem document (RFC 9457) with the type `application/problem+json`. The one exception is
`416`, the answer to a range outside a file (`getLibraryFileContent`), which is plain text.

```json
{
  "type": "about:blank",
  "title": "Service Unavailable",
  "status": 503,
  "code": "not_ready",
  "correlation_id": "9b1f0c6d5e8a47c2b3d4f5061728394a"
}
```

- Decide by `code`. It is stable: a released code does not change its meaning. The other texts may change. The
  contract lists every code that the service sends, in the enum of `Problem.code`. Codes may be added, so treat one that
  you do not know by the status.
- Show `detail` to the user, when there is one.
- `429` `throttled`, `503` `busy` and `503` `external_sign_in_unavailable` carry the header `Retry-After`: the seconds
  to wait before trying again.
- `errors`, when it is there, names the fields that were refused, each with a message.
- Report `correlation_id` to the operator, who finds the log entries of the request with it. The exception is a file
  that comes in parts: when adding it fails, the entry has the ID of the request that started the upload. Every answer
  also carries it in the header `X-Request-ID`. A request can bring its own value in that header, see
  [OBSERVABILITY](OBSERVABILITY.md#logs).

## Changing the API

The document comes first and the code follows from it:

1. Change `api/openapi.yaml`, the one description of the API. A feature that is being planned may hold its contract in
   its folder of `specs/`; when the feature is built, that file is replaced by a few lines that point to
   `api/openapi.yaml`, and nothing compares the two. Every operation has a summary and a tag, and its `operationId`
   starts with the verb of its method: `get` or `list` for `GET`, `create` for a `POST` that adds something, `put` for a
   `PUT` that stores what the body holds, `update` for a `PATCH` and `delete` for `DELETE`; an action names its own verb.
   A request or answer body is a named schema of `components/schemas`, never written in place, so that the generated
   code has names of the document's own. `task lint` checks the document with vacuum and the rules of `api/vacuum.yaml`.
2. Run `task generate`. It writes the server interface and the types of the web app again.
3. Implement the operation in `internal/httpapi`, on the handler type of its area. The build fails until it is there.
4. Commit the document, the generated code and the implementation together.

`task generate:check` fails when the committed generated code does not match the document, and `task check` runs it. The
tests also compare the answers of the server with the document.
