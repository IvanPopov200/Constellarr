-- Device tokens follow the account's permissions and end when its password changes.
ALTER TABLE auth_tokens ADD COLUMN device boolean NOT NULL DEFAULT false;
