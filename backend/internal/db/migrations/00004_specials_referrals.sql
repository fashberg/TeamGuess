-- +goose Up

-- Special questions: count/commonality templates per tenant. Answers are computed server-side from the
-- directory (never by the AI). {value} = sampled value, {company} = tenant name.
CREATE TABLE special_templates (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    kind        text NOT NULL,              -- count | most | total
    field       text NOT NULL DEFAULT '',   -- given_name | surname | surname_initial | department | location | job_title
    op          text NOT NULL DEFAULT 'equals', -- equals | startsWith | endsWith | contains
    value_mode  text NOT NULL DEFAULT 'sample', -- sample (draw from the directory) | fixed
    value       text NOT NULL DEFAULT '',   -- for fixed
    min_count   int  NOT NULL DEFAULT 3,    -- Condition: value must occur at least this often
    min_level   int  NOT NULL DEFAULT 2,
    text_de     text NOT NULL,
    text_en     text NOT NULL,
    source      text NOT NULL DEFAULT 'builtin', -- builtin | ai | admin
    enabled     boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX special_templates_tenant ON special_templates (tenant_id, enabled);

ALTER TABLE tenants ADD COLUMN special_hash text, ADD COLUMN special_generated_at timestamptz;

-- Daily bonus (streak from day 2, after 5 questions): day it was last credited
ALTER TABLE player_stats ADD COLUMN daily_bonus_date date;

-- Invitations of colleagues (referral code → points on first login)
ALTER TABLE users ADD COLUMN first_login_at timestamptz;
-- Existing users who have already played count as already logged in (no retroactive invitation points)
UPDATE users u SET first_login_at = coalesce(u.last_active_at, now())
WHERE u.last_active_at IS NOT NULL OR EXISTS (SELECT 1 FROM player_stats s WHERE s.user_id = u.id);
CREATE TABLE referral_codes (
    user_id   uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    code      text NOT NULL UNIQUE
);
CREATE TABLE referrals (
    id         bigserial PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    inviter_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    invitee_id uuid NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    points     int  NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX referrals_inviter ON referrals (inviter_id);

-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['special_templates','referral_codes','referrals'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid) WITH CHECK (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid)', t);
    END LOOP;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON special_templates, referral_codes, referrals TO teamguess_app;
        GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS referrals, referral_codes, special_templates;
ALTER TABLE users DROP COLUMN first_login_at;
ALTER TABLE player_stats DROP COLUMN daily_bonus_date;
ALTER TABLE tenants DROP COLUMN special_hash, DROP COLUMN special_generated_at;
