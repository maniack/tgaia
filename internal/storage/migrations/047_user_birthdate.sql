-- Birthdates are fetched with getChat and are optional: zero means unknown or
-- hidden by the user's privacy settings. birthdate_checked_at drives refresh.
ALTER TABLE seen_users ADD COLUMN birth_day SMALLINT NOT NULL DEFAULT 0;
ALTER TABLE seen_users ADD COLUMN birth_month SMALLINT NOT NULL DEFAULT 0;
ALTER TABLE seen_users ADD COLUMN birth_year INTEGER NOT NULL DEFAULT 0;
ALTER TABLE seen_users ADD COLUMN birthdate_checked_at BIGINT NOT NULL DEFAULT 0;
CREATE INDEX seen_users_birthdate_due ON seen_users(agent_id,birthdate_checked_at);
