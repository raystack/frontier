ALTER TABLE prospects ADD COLUMN IF NOT EXISTS user_id uuid;
ALTER TABLE prospects ADD COLUMN IF NOT EXISTS org_id uuid;

CREATE UNIQUE INDEX IF NOT EXISTS uq_prospects_email_activity_no_user ON prospects (email, activity) WHERE user_id IS NULL;
ALTER TABLE prospects DROP CONSTRAINT IF EXISTS prospects_email_activity_key;
