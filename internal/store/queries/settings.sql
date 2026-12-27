-- name: ListSettings :many
-- ListSettings returns the stored settings of one scope and owner in key order: the instance settings (owner nil) or
-- the settings of one user, never another user's. In these queries the owner is user_id, or the nil UUID for an
-- instance setting: the expression the identity index settings_identity_key is built on (00003_accounts.sql), so
-- every lookup by identity uses that index.
SELECT scope, user_id, key, value, ciphertext, key_id, updated_at, updated_by
FROM settings
WHERE scope = @scope AND coalesce(user_id, '00000000-0000-0000-0000-000000000000'::uuid) = @owner::uuid
ORDER BY key;

-- name: GetSetting :one
-- GetSetting returns the stored setting of a scope, owner and key.
SELECT scope, user_id, key, value, ciphertext, key_id, updated_at, updated_by
FROM settings
WHERE scope = @scope AND coalesce(user_id, '00000000-0000-0000-0000-000000000000'::uuid) = @owner::uuid
    AND key = @key;

-- name: UpsertSetting :one
-- UpsertSetting stores a setting, replacing the stored one of the same identity. Exactly one of value and ciphertext
-- is given; the conflict target repeats the expression of the identity index verbatim, as PostgreSQL requires.
INSERT INTO settings (scope, user_id, key, value, ciphertext, key_id, updated_at, updated_by)
VALUES (@scope, @user_id, @key, @value, @ciphertext, @key_id, @updated_at, @updated_by)
ON CONFLICT (scope, coalesce(user_id, '00000000-0000-0000-0000-000000000000'::uuid), key) DO UPDATE
SET value = excluded.value,
    ciphertext = excluded.ciphertext,
    key_id = excluded.key_id,
    updated_at = excluded.updated_at,
    updated_by = excluded.updated_by
RETURNING scope, user_id, key, value, ciphertext, key_id, updated_at, updated_by;

-- name: DeleteSetting :execrows
-- DeleteSetting removes the stored setting of a scope, owner and key, so its default applies again; it reports
-- whether there was one.
DELETE FROM settings
WHERE scope = @scope AND coalesce(user_id, '00000000-0000-0000-0000-000000000000'::uuid) = @owner::uuid
    AND key = @key;

-- name: ListSettingKeyIDs :many
-- ListSettingKeyIDs returns the IDs of the encryption keys that stored secret settings are encrypted under, in
-- order: the start-up check refuses to run without one of them.
SELECT DISTINCT key_id::text AS key_id
FROM settings
WHERE key_id IS NOT NULL
ORDER BY key_id;

-- name: ListSettingsToReencrypt :many
-- ListSettingsToReencrypt returns up to @batch_size stored secrets that are encrypted under a key other than
-- @primary_key_id, in identity order, starting after the identity (@after_scope, @after_owner, @after_key). The
-- re-encryption pages through them with that cursor rather than asking again for the first rows, so a row that
-- cannot be re-encrypted does not hold up the rows behind it. Start with an empty scope, the nil owner and an empty
-- key. The order and the cursor are the identity index settings_identity_key (00003_accounts.sql).
SELECT scope, user_id, key, value, ciphertext, key_id, updated_at, updated_by
FROM settings
WHERE key_id IS NOT NULL AND key_id <> @primary_key_id::text
    AND (scope, coalesce(user_id, '00000000-0000-0000-0000-000000000000'::uuid), key)
        > (@after_scope::text, @after_owner::uuid, @after_key::text)
ORDER BY scope, coalesce(user_id, '00000000-0000-0000-0000-000000000000'::uuid), key
LIMIT @batch_size::int;

-- name: ReencryptSetting :execrows
-- ReencryptSetting replaces the ciphertext of a stored secret and the key ID that goes with it, but only while both
-- are still what the caller read (@old_ciphertext, @old_key_id): a secret that a user changed in the meantime is
-- left alone, and the statement reports 0 rows. It does not touch updated_at or updated_by: re-encrypting does not
-- change the secret, so "last changed" keeps naming the last change a person made.
UPDATE settings
SET ciphertext = @new_ciphertext, key_id = @new_key_id
WHERE scope = @scope AND coalesce(user_id, '00000000-0000-0000-0000-000000000000'::uuid) = @owner::uuid
    AND key = @key AND ciphertext = @old_ciphertext AND key_id = @old_key_id;

-- name: CountSettingsToReencrypt :one
-- CountSettingsToReencrypt returns how many stored secrets are encrypted under a key other than @primary_key_id:
-- the old keys can be removed once it is zero.
SELECT count(*)
FROM settings
WHERE key_id IS NOT NULL AND key_id <> @primary_key_id::text;
