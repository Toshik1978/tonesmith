# Encryption keys

`ENCRYPTION_KEYS` holds the keys that encrypt the secrets stored in the database: the client secrets of identity
providers and the keys of the authenticator apps of users. [Configuration](CONFIGURATION.md#settings) says how to
supply it.

## Format

The value is a list of `id:base64` entries separated by commas. A key is 32 random bytes in standard base64; its ID is
1 to 64 letters, digits, `.`, `_` or `-`, and may not repeat. This prints an entry:

```bash
printf 'k1:%s\n' "$(openssl rand -base64 32)"
```

The first key is the primary key: new and changed secrets are encrypted with it. The others only read what is stored
under them. Each stored secret records the ID of its key.

The keys are not in the database. Back them up separately: without its key a secret cannot be read, so a database
backup is of use for its secrets only together with the keys of the same time.

## Checks at start

The database keeps, for every key ID it has seen, a known value encrypted under that key. Before it serves anything,
the service checks the configured keys against the database and stops with exit code 1, naming the key ID, when

- a key does not decrypt the value kept for its ID, so it is not the key that ID stood for before (`wrong encryption
  key`). Give a new key a new ID, never the ID of another key.
- a stored secret is encrypted under an ID that is not configured (`missing encryption key`). Put the key back, or see
  [A lost key](#a-lost-key).

A new ID is recorded by the first start that passes these checks. An ID that the database has seen but no secret uses
any more may be left out: that is how an old key is retired. When the checks pass, the log has
`encryption keys verified` with the configured IDs in `keyring.key_ids`.

## Rotating a key

A rotation replaces the primary key without entering any secret again. With one instance:

1. Generate a key with a new ID and put it first, keeping the old one: `ENCRYPTION_KEYS=k2:<new key>,k1:<old key>`.
   Restart the service.
2. The start finds secrets under a key other than the primary one, logs `reencryption enqueued` and runs the
   background job `reencrypt_secrets`. The job encrypts them under the new key, 100 at a time, while the service
   serves. A secret that somebody changes meanwhile stays as they saved it. Nobody's "last changed" time or user
   changes.
3. Wait for the log entry `reencryption complete`. `reencrypted` is how many secrets it moved, and `remaining` how many
   are still under another key.
4. When `remaining` is `0`, remove the old key, so that only `k2:<new key>` is configured, and restart. Keep the old key
   itself with the database backups made before the rotation: their secrets can be read only with it.

If `remaining` is not `0`, the entry is a warning, and each secret that could not be decrypted has a `secret left under
its key` warning before it, with the setting, the user and the key ID. Keep the old key as long as secrets are under it:
the service does not start without it. A secret that the old key does not decrypt either, such as a row that was
altered, stays where it is until it is stored anew: enter the client secret of that identity provider again, or remove
that authenticator app and let its user set up a new one. A job that fails, for example because the database is gone, is
tried again with growing waits and does only what is left.

You can also ask the database which keys are in use:

```bash
docker compose exec -T postgres psql --username=postgres --dbname=tonesmith \
  --command="select key_id, count(*) from settings where ciphertext is not null group by key_id"
```

### Several instances

Every instance must be able to read what any other writes, so roll the change out in two steps: first add the new key
second (`k1:<old key>,k2:<new key>`) on every instance, then put it first (`k2:<new key>,k1:<old key>`) on every
instance. Once all have it first, ask the database which keys are in use. If secrets are still under the old key (an
instance had not restarted yet may have saved one), restart one instance, which moves them, and wait for `reencryption
complete`. Remove the old key only when the database names no key but the new one.

Only an instance whose primary key is the one the job was queued for runs it. Another one that picks it up touches
nothing, logs `reencryption deferred` and puts it back for a minute. A job that no such instance has taken 30 minutes
after it was queued, as when a rotation was undone, is cancelled with the warning `reencryption cancelled`. The next
start that finds secrets to move queues a new one.

## A lost key

A lost key cannot be recovered, and neither can the secrets encrypted under it. To start without it, back up the
database, delete the secrets stored under its ID, and start with a key with a new ID in its place:

```bash
docker compose exec -T postgres psql --username=postgres --dbname=tonesmith \
  --command="delete from settings where key_id = 'k1'"
```

Then repair what used them:

- **Identity providers.** Until it has its client secret again, nobody can sign in through a provider. An administrator
  enters it under **Settings**, **Identity providers**, **Edit**. Passwords and passkeys work as before. If password
  sign-in is off and no administrator has a passkey or is still signed in,
  [turn it on](TROUBLESHOOTING.md#nobody-can-sign-in) first.
- **Authenticator apps.** A code of an app whose key is gone is no longer accepted, while recovery codes still work.
  Remove each such app and let its user set up a new one ([A lost phone](AUTHENTICATION.md#a-lost-phone)).
