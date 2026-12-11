ALTER TABLE prospects ADD CONSTRAINT prospects_email_activity_key UNIQUE (email, activity);
DROP INDEX IF EXISTS uq_prospects_email_activity_no_user;

ALTER TABLE prospects DROP COLUMN IF EXISTS org_id;
ALTER TABLE prospects DROP COLUMN IF EXISTS user_id;
