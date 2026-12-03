-- +goose Up

-- Tenants (customers). System table: only read/written via the owner pool.
CREATE TABLE tenants (
    id                      uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name                    text NOT NULL,
    slug                    text NOT NULL UNIQUE,
    entra_tenant_id         text UNIQUE,
    email_domains           text[] NOT NULL DEFAULT '{}',
    graph_client_id         text,
    graph_client_secret_enc text,
    ai_settings             jsonb,             -- NULL = use global AI settings
    settings                jsonb NOT NULL DEFAULT '{}',
    status                  text NOT NULL DEFAULT 'active',
    last_sync_at            timestamptz,
    last_sync_status        text,
    created_at              timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE platform_settings (
    key        text PRIMARY KEY,
    value      jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE departments (
    id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name      text NOT NULL,
    UNIQUE (tenant_id, name)
);

CREATE TABLE users (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id            uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    entra_oid            text,
    email                text NOT NULL,
    display_name         text NOT NULL,
    given_name           text,
    surname              text,
    department_id        uuid REFERENCES departments(id) ON DELETE SET NULL,
    job_title            text,
    manager_id           uuid REFERENCES users(id) ON DELETE SET NULL,
    photo_key            text,
    account_enabled      boolean NOT NULL DEFAULT true,
    role                 text NOT NULL DEFAULT 'player', -- player | tenant_admin | super_admin
    exclude_from_autogen boolean NOT NULL DEFAULT false,
    last_active_at       timestamptz,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, email),
    UNIQUE (tenant_id, entra_oid)
);
CREATE INDEX users_tenant_dept ON users (tenant_id, department_id);
CREATE INDEX users_email ON users (lower(email));

CREATE TABLE user_settings (
    user_id       uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    locale        text NOT NULL DEFAULT 'auto',   -- auto | de | en
    theme         text NOT NULL DEFAULT 'system', -- system | light | dark
    notifications boolean NOT NULL DEFAULT true,
    sound         boolean NOT NULL DEFAULT true,
    updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE player_stats (
    user_id          uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    tenant_id        uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    xp               bigint NOT NULL DEFAULT 0,
    level            int NOT NULL DEFAULT 1,
    points           bigint NOT NULL DEFAULT 0,
    answered         int NOT NULL DEFAULT 0,
    correct          int NOT NULL DEFAULT 0,
    skipped          int NOT NULL DEFAULT 0,
    combo            int NOT NULL DEFAULT 0,
    best_combo       int NOT NULL DEFAULT 0,
    streak_days      int NOT NULL DEFAULT 0,
    best_streak      int NOT NULL DEFAULT 0,
    last_played_date date,
    credits          int NOT NULL DEFAULT 0,  -- available credits for own questions
    credit_progress  int NOT NULL DEFAULT 0,  -- correct answers towards the next credit (0..9)
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX player_stats_points ON player_stats (tenant_id, points DESC);

-- Personalized questions. Auto-generated questions are NOT stored (on the fly).
-- options: [{kind: self|user|department|random|text, ref?: uuid, de?: text, en?: text}], index 0 = correct.
CREATE TABLE questions (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id           uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    creator_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    category            text NOT NULL,           -- personal | general
    target              text NOT NULL,           -- person | department | freetext
    source_lang         text NOT NULL,           -- de | en
    text_de             text,
    text_en             text,
    image_key           text,
    options             jsonb NOT NULL,
    status              text NOT NULL DEFAULT 'pending', -- pending | review | active | rejected | deactivated
    status_reason       text,
    plays               int NOT NULL DEFAULT 0,
    correct             int NOT NULL DEFAULT 0,
    skips               int NOT NULL DEFAULT 0,
    rank_score          double precision NOT NULL DEFAULT 1,
    last_shown_at       timestamptz,
    activated_at        timestamptz,
    deactivated_at      timestamptz,
    created_at          timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX questions_active ON questions (tenant_id, status, rank_score DESC);
CREATE INDEX questions_creator ON questions (creator_id, created_at DESC);

-- Stats per auto-generated (template, subject) – so the same lifecycle rules apply.
CREATE TABLE autogen_stats (
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    template       text NOT NULL,
    subject_id     uuid NOT NULL,
    plays          int NOT NULL DEFAULT 0,
    correct        int NOT NULL DEFAULT 0,
    skips          int NOT NULL DEFAULT 0,
    last_shown_at  timestamptz,
    disabled       boolean NOT NULL DEFAULT false,
    disabled_reason text,
    PRIMARY KEY (tenant_id, template, subject_id)
);

-- Server-side "ticket" per served question. The correct answer never leaves the server.
CREATE TABLE question_instances (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind          text NOT NULL,         -- auto | personalized
    question_id   uuid REFERENCES questions(id) ON DELETE CASCADE,
    template      text,
    subject_id    uuid,
    payload       jsonb NOT NULL,        -- what the client sees (text de/en, image, options)
    correct_index int NOT NULL,
    difficulty    int NOT NULL DEFAULT 1,
    is_qotd       boolean NOT NULL DEFAULT false,
    issued_at     timestamptz NOT NULL DEFAULT now(),
    answered_at   timestamptz,
    chosen_index  int,
    result        text,                  -- correct | wrong | skipped | expired
    points        int NOT NULL DEFAULT 0
);
CREATE INDEX qi_user_open ON question_instances (user_id, issued_at DESC) WHERE result IS NULL;
CREATE INDEX qi_user_question ON question_instances (user_id, question_id) WHERE question_id IS NOT NULL;
CREATE INDEX qi_user_auto ON question_instances (user_id, template, subject_id) WHERE kind = 'auto';
CREATE INDEX qi_question ON question_instances (question_id) WHERE question_id IS NOT NULL;

CREATE TABLE points_ledger (
    id         bigserial PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    points     int NOT NULL,
    reason     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX points_ledger_tenant_time ON points_ledger (tenant_id, created_at);

CREATE TABLE question_of_day (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    day         date NOT NULL,
    question_id uuid REFERENCES questions(id) ON DELETE SET NULL,
    template    text,
    subject_id  uuid,
    PRIMARY KEY (tenant_id, day)
);

CREATE TABLE moderation_log (
    id          bigserial PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    question_id uuid REFERENCES questions(id) ON DELETE CASCADE,
    provider    text NOT NULL,
    model       text NOT NULL,
    verdict     text NOT NULL,     -- approved | rejected | review | error
    reasons     text,
    raw         jsonb,
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- Simple job queue (FOR UPDATE SKIP LOCKED). System table.
CREATE TABLE jobs (
    id           bigserial PRIMARY KEY,
    kind         text NOT NULL,
    payload      jsonb NOT NULL DEFAULT '{}',
    dedupe_key   text UNIQUE,
    run_at       timestamptz NOT NULL DEFAULT now(),
    attempts     int NOT NULL DEFAULT 0,
    max_attempts int NOT NULL DEFAULT 5,
    locked_at    timestamptz,
    last_error   text,
    done_at      timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX jobs_due ON jobs (run_at) WHERE done_at IS NULL;

-- Row-level security: the app pool sets app.tenant_id per transaction.
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['departments','users','user_settings','player_stats','questions',
                             'autogen_stats','question_instances','points_ledger','question_of_day','moderation_log']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid) WITH CHECK (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid)', t);
    END LOOP;

    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT USAGE ON SCHEMA public TO teamguess_app;
        GRANT SELECT, INSERT, UPDATE, DELETE ON departments, users, user_settings, player_stats, questions,
              autogen_stats, question_instances, points_ledger, question_of_day, moderation_log TO teamguess_app;
        GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS jobs, moderation_log, question_of_day, points_ledger, question_instances,
    autogen_stats, questions, player_stats, user_settings, users, departments, platform_settings, tenants CASCADE;
