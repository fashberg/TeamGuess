# TeamGuess – Notes for Claude

Multi-tenant get-to-know-your-colleagues app. Overview and game rules: docs/REFERENCE.md (README.md is the GitHub front page); operations/deployment: docs/HOWTO.md.

## Language
- **All code comments, Markdown/docs (README, HOWTO, CLAUDE.md, …), script/manifest comments and commit messages are written in English – regardless of the language the user prompts in.** UI texts live in `web/messages/de.json` + `en.json` (always maintain both).
- **Every new or changed user-visible string must be checked for both editions (company and family)**: no "Team/Kolleg:innen/Abteilung/Firma/Mitarbeiter" wording in family tenants – add a `familyOverrides` entry (deep-merged by `EditionMessages`) or make backend texts edition-aware (`tenant.IsFamily()`); conversely no family wording in company tenants.

## Structure
- `backend/` Go (chi, pgx v5, goose). Migrations are embedded in `internal/db/migrations/` (sequential `000NN_name.sql`, run on API start). New tables with `tenant_id` get the RLS policy `tenant_isolation` + a grant to `teamguess_app` (template: `00012_learn_trainer.sql`).
  - `internal/family` family edition domain (pure Go): kinship graph, inference ≤ 5 steps, DE/EN labels, relation validation; storage in `store/family.go` (`family_persons`, `family_relations`, `family_contributions`), API in `api/family_*.go`. `tenants.edition` (company | family) is immutable; family tenants are manual-only, no domains, status invite/beta/inactive, plan objects = users + persons without login (family Free = 100).
  - `internal/store` SQL access, `internal/game` game logic (templates, distance, learning coach, daily limit, answers), `internal/api` HTTP handlers, `internal/jobs` custom job queue + scheduler, `internal/ai` AI providers (fake provider for tests), `internal/directory` directory/initials/departments.
  - Tenant-scoped access via `db.InTenant(ctx, tenantID, func(tx) …)` (RLS); cross-tenant/platform access via `DB.Sys`.
  - Live 1:1 duel: `game/duel.go` (state machine under row locks, lazy deadlines + timers, question pool from the lobby generator with closeness balance and history filter), `store/duel.go`, `api/duel.go`; `duel_results` feeds the "1:1" leaderboard.
  - Chat (1:1 + family group chats): `api/chat.go` (rules: family visibility, company only after a duel, under 14 only in the 30-min window after a duel, blocked while impersonating), `store/chat.go`, `game/chat.go`. Message text is encrypted at rest (`secret.Box`, conversation id as AD) – never log or decrypt contents outside the handlers. Groups: `api/chat_groups.go`, `store/chat_groups.go` (1–4 moderators, last moderator leaving → longest member auto-promoted, last member leaving deletes the group; under 14 can't be added; system messages = unencrypted `chat_messages.system` JSON with user ids). Every read path must respect `chat_members.visible_from` (history cut-off chosen when adding).
  - Chat notifications: Web Push `api/push.go` (`s.notifyChatPush(ctx, tenant, convID, senderID, recipients, photo)` after a message is stored; VAPID keys generated once in `platform_settings` "webpush"; endpoints only of known push services), `store/push.go` (`push_subscriptions`), service worker `web/public/sw.js`, client `web/src/lib/push.ts`; daily email about unread messages `api/chat_mail.go` (job `chat_mail`). Payloads/mails never contain message text. Settings `chatPush`/`chatMail` (`user_settings.chat_push`/`chat_mail`).
  - Family age rules: `game/kids.go` (kids mode < 14: 2 min per question, no deductions, separate score – `player_stats.points` always holds the current mode's score, `points_ledger.kids` the booking mode; merge at 14 via `kids_sync`), `game/mature.go` (`IsUnder14`, "E" questions hidden for under 14). Partial birth dates count as the latest possible day.
  - Tenant plans (free/basic/pro/unlimited): definitions + checks in `internal/plans` (`CheckUserChange`, `CheckNewUser`, `ObjectBudget`), usage counting in `store.CountPlanUsage` – new role/user/people-record code paths must go through them.
- `web/` bottom nav: family Start | Spiel (`/game` hub: play, 1:1, leaderboard, questions, moderation) | Familie | Chat | Profil, company Start | Spiel | Rangliste | Firma | Profil – the "Spiel" item stays active on `/play`, `/duel`, `/my-questions`, `/create` (and `/leaderboard` in family tenants).
- `web/` Next.js 15 App Router, React 19, MUI 6 (CssVarsProvider), RTK Query (`src/lib/api.ts` + `injectEndpoints` files), next-intl (`messages/de.json`, `en.json` – always maintain both).
- `deploy/helm/teamguess` Helm chart (`legacyManifests: true` adopts a `deploy/k8s` installation), `deploy/compose/` single-host Docker Compose + Caddy, guide `docs/DEPLOY.md`; CI in `.github/workflows/` (ci, images → GHCR incl. weekly no-cache rebuild, helm on `v*` tags) and `.gitlab-ci.yml`. The web image is generic: never bake `API_URL` into the build.
- `deploy/k8s/` k3s manifests and scripts, per-installation target files `.secrets/targets/<target>.env` (gitignored, template `deploy/targets/example.env`; the public instance teamguess.app runs in subdomain mode, private single-host installations in single mode), `bin/ktg` = kubectl with the kubeconfig from `.secrets/` (`TARGET=cloud1 bin/ktg …`).

## Operating modes: subdomain (`BASE_DOMAIN`) or single tenant (`TENANT`)
- Empty = single mode (one host, `/login/<slug>`, PUBLIC_URL). Set (e.g. `teamguess.app`) = `<base>` landing page, `admin.<base>` platform console (no game; tenants opened via the enter handoff, `api/enter.go`), `<slug>.<base>` tenant. Super admin inside a tenant = per-session elevation (`Principal.SuperAdmin`, `api/elevation.go`) or a visitor session (`Principal.Visitor`, no users row in that tenant) – never rely on `users.role` alone for super admin checks. Host classification/URL building/enforcement: `backend/internal/api/hosts.go` (host from `X-Forwarded-Host`, set by the ingress controller – ingress-nginx or Traefik – and the web app's same-origin proxy in `web/src/middleware.ts`, upstream = runtime env `API_URL`).
- Never build URLs from `Cfg.PublicURL` directly: use `s.tenantURL(slug)`, `s.tenantLoginURL(slug)`, `s.requestOrigin(r)`. New login endpoints must respect `s.hostSlug` / `s.loginHostError`.
- Deploy: `06-certificate.yaml` + `60-ingress-subdomains.yaml` replace `60-ingress.yaml` when BASE_DOMAIN is set (scripts choose). Local test: `BASE_DOMAIN=lvh.me PUBLIC_URL=http://lvh.me:1337` for the API, `BASE_DOMAIN=lvh.me` for web → `http://demo.lvh.me:1337`.
- Demo tenants: `DEMO_TENANTS=demo:company,familydemo:family,hillcrest:company:paper,pickleton:family:toon` (API ConfigMap, teamguess.app; format `slug:edition[:dataset]`) – created and filled with demo data on API start if missing (`seed.EnsureDemoTenants`, idempotent; no `exec` needed).
  - Demo tenants are public → hardened (`api/demo_guard.go`): guest sessions end after 60 min (`auth.DemoSessionAge`) and the `demo_guests` job purges them with their uploads; non-staff can't invite/chat/set credentials/edit family persons (`403 demo_forbidden`, add new invite/credential/destructive routes to `demoRules`); uploads ≤ 1 MB (every upload route must use `s.uploadLimit`); no mail/push; every AI call charges the demo pool first (`ChargeAI`, or `Engine.ChargeDemoAI` for staff/system work – new AI call sites must do one of them). Nightly `demo_reset` job (`api/demo_reset.go`) restores the seeded snapshot `_demo/<tenant id>.zip`; new tenant-scoped tables that visitors can fill must be in `tenantio.tables` or in `demoTenantTables`. Datasets: default (fictional colleagues / Brandt family with AI-generated portraits of fictional people embedded in `seed/portraits/`), `paper` (Hillcrest Paper Co., invented company demo, `seed/paper.go`), `toon` (the Pickletons of Puddington, invented cartoon family with social relations, `seed/toon.go`); both use original illustrated avatars (`internal/avatar`), are reachable only via their subdomain and are not linked on the landing page. Unknown datasets in DEMO_TENANTS are skipped with a warning. Never use real people, celebrities or characters of known works in demo/test data.
- Single tenant: `TENANT=<slug>` (API ConfigMap) → `/login` goes straight to that tenant's sign-in. There is no "default tenant" setting in the DB any more.
- Roles: employee < player < moderator < tenant_admin < super_admin. Moderators reach only `/api/admin/overview`, `/api/admin/questions*`, `/api/admin/company-questions*`, `/api/admin/reports*`, `/api/admin/family-moderation*`, `GET /api/admin/genders`, `PUT /api/admin/users/{id}/gender`, `PUT /api/admin/users/{id}/age` (`requireStaff`); everything else under `/api/admin` needs `requireAdmin`.

## Local
- Infra via `docker compose up -d`: Postgres :55432, Redis :56380, Mailpit :1025/:8025. Web on :1337 (`npx -y pnpm@9.15.9 dev` in `web/` – Turbopack; `dev:webpack` as fallback), API on :8080. Never start a second `next dev` in `web/` (shared `.next`).
- Restart the API: `cd backend && go build -o bin/server ./cmd/server`, kill the PID from `ss -ltnp | grep ':8080 '` (no `pkill -f`), then start it in the background with `DEV_AUTH=true` (+ SMTP pointing at Mailpit).
- Frontend package manager: pnpm, not npm.

## Checks before committing
- `cd backend && go vet ./... && go test -p 1 ./...` (DB tests need running infra; `-p 1` because of the shared DB)
- `cd web && npx tsc --noEmit -p .`
- **Public repo hygiene:** `internal/hygiene` (part of `go test ./...`) fails if a tracked file, path, commit message or author contains names of private installations/customers/family tenants (list base64-encoded in the test) or a real-looking Entra client/tenant id. Private installation details belong in `.secrets/` only; never mention them in commit messages.
- **Parallel agents/terminals share the local stack:** never restart the shared API on :8080 or kill another run's e2e server while others may be working; only the main session restarts the API. Give each parallel e2e run its own server: `E2E_PORT=<free port> E2E_DIST=.next-e2e-<name> npx -y pnpm@9.15.9 e2e:prod --workers=1 …` (delete the dist dir afterwards).
- Local e2e artifacts: demo players who played a lot (e.g. "Jonas", "Lea") end up at the level-5 own-question gate, so tests that start `/play` with them fail locally – not a regression. On the dev server the Next.js dev-tools badge (bottom right) can cover buttons there (e.g. chat send).
- E2E: `cd web && npx -y pnpm@9.15.9 e2e:prod --workers=1` – builds a production bundle into `.next-e2e` and serves it on :1338 (no on-demand compiling → fast and stable; reuses a running :1338 server). `npx playwright test --workers=1` runs against the dev server on :1337 instead. globalSetup turns off the demo tenant's daily limit; results/screenshots go to `../e2e-results` (outside web/, ignored by the dev watcher).

## Conventions
- Secrets only in `.secrets/` (gitignored) – never commit or print them.
- Audio (music/sounds): only web-ready files go into the repo, in `backend/internal/assets/audio/` (served via `/api/media/audio/<file>`): MP3, 96 kbps, 48 kHz, stereo, no metadata, lowercase kebab-case names (`ffmpeg -i in.mp3 -map_metadata -1 -c:a libmp3lame -b:a 96k -ar 48000 out.mp3`). Never commit originals (delete them after converting); generated sounds come from `assets/audio/generate-sfx.sh`. Short UI signals (waiting-room chime, duel "bing") are synthesized with WebAudio in `web/src/lib/audio.ts` (no files); every sound respects the audio mode (off/sfx/all).
- Changing game rules → also update the help page (`/help`, texts in `web/messages/*.json` under `help.sections`) and docs/REFERENCE.md.
- Logging (`internal/logs`, persisted to `system_logs` for the super admin log viewer): in handlers use `slog.InfoContext(r.Context(), …)` (`WarnContext`/`ErrorContext`) so IP/tenant/user/request id are attached; goroutines outliving the request log with `logs.Detach(r.Context())`. Audit messages start with `"audit: "`; mark events that must be kept long (deletions/purges, tenant/role/secret/SSO/SMTP changes, super admin logins, backup/restore) with `"critical", true`. Known attributes: `tenant` (UUID or slug; `""` = platform-wide), `by` (actor), `user` (subject). Never log secrets, passwords, PINs, tokens or full email addresses of unknown people.
- Privacy: add new personal game data to `store.PurgeGameData` (family person-level data: `store.PurgeFamilyPerson`); keep the default privacy text in `backend/internal/api/defaults/privacy_*.txt` up to date.
- Large feature package: delegate backend/frontend to separate agents in parallel.

## UI style guide
- **Corner radius: never stronger than the other boxes.** Inner boxes/rows/highlights use the theme radius (`borderRadius: 1` = `theme.shape.borderRadius`), cards keep the MuiPaper default. No pill-shaped boxes (`borderRadius: 2`+ on boxes, `999`/`"50px"`); round shapes only for avatars/badges (`"50%"`) and chips.

## Deployment
- Build images from a clean git worktree (`TARGETS="<a> <b>" deploy/k8s/03-images.sh`, pushes to each target's Harbor, generates the SBOM), then per target `TARGET=<target> bin/ktg rollout restart deploy/teamguess-api deploy/teamguess-web`. Prod rollouts only on explicit request; do not write into pods via `exec`.
- Rollouts are zero-downtime (RollingUpdate `maxSurge: 1`/`maxUnavailable: 0`, readiness `/readyz`, the API waits 5 s after SIGTERM and then shuts down cleanly) → migrations must be backward compatible only (the old pod briefly runs against the new schema). Manifest changes: `envsubst … < deploy/k8s/manifests/<file>.yaml | bin/ktg apply -f -` (variables: see HOWTO "Rolling out updates") or `02-setup.sh`.

## Benchmarking (`backend/cmd/bench`)
Simulates players (next question, answering/skipping, /me, leaderboard, question of the day …) and prints p50/p95/p99 per endpoint, status codes (an "only 200" line when codes are mixed) and a timeline of requests > 1 s.

**Local** (DEV_AUTH, demo tenant):
```bash
cd backend && go run ./cmd/bench -users 50 -duration 60s -compose ..   # -compose: watch Postgres locks/active queries
```
- `/game/next` is rate-limited per person (1 per 1.2 s, 40/min → 429 `too_fast`); without an exemption the bench mostly measures 429s. For load runs, start the API and the bench with the same `LOADTEST_TOKEN` (header `X-Loadtest-Token` lifts the game limit).
- After many runs the demo players get stuck at the level 5 gate (`game/next` → 403 `questions_required`). Back up `player_stats` beforehand, reset XP/level, restore afterwards (table `bench_stats_backup`).
- `/directory/random` is limited to 120 requests/hour per person (directory limits; admins and loadtest token exempt) → locally, long runs get 429 on this endpoint (test artifact).
- The demo tenant has only ~60 player accounts: with more clients, sessions share an account → many 409 `already_answered` (test artifact).
- Locally, bench, API and Postgres share the CPU – from ~500 clients on you are measuring the machine, not the app.

**Against prod** (temporary loadtest tenant, only on explicit request):
1. Token: `.secrets/loadtest.env` (`LOADTEST_TOKEN=…`, `LOADTEST_USERS=500`). Create and set the secret:
   `bin/ktg create secret generic teamguess-loadtest --from-env-file=.secrets/loadtest.env` and `bin/ktg set env deploy/teamguess-api --from=secret/teamguess-loadtest`.
   On startup the API synchronously creates the tenant `loadtest` (domain `loadtest.teamguess.local`, no daily limit); dev login and the rate-limit exemption only apply with the `X-Loadtest-Token` header and only for this tenant.
2. Run: `set -a; . ../.secrets/loadtest.env; set +a; go run ./cmd/bench -users 100 -duration 60s -base https://<single-host target> -tenant loadtest -compose ""` (subdomain targets: `-base https://loadtest.teamguess.app`). For fresh accounts (level gate) use `-offset 100`, `-offset 200` …
3. Clean up: `bin/ktg set env deploy/teamguess-api LOADTEST_TOKEN- LOADTEST_USERS-` and `bin/ktg delete secret teamguess-loadtest`. Without the token, the API deletes the tenant including photos on startup.
4. Check the server side: the API logs requests > 500 ms as `slow request` (`bin/ktg logs deploy/teamguess-api | grep "slow request"`). Many slow requests on the client but none in the log → network path, not the server.

**Results (2026-10-24):**
| Run | Throughput | game/next p50/p95 | game/answer p50/p95 | Errors |
|---|---|---|---|---|
| local, 50 clients | 408 req/s | 17/21 ms | 11/15 ms | 0 |
| local, 500 clients (CPU-bound) | 1,728 req/s | 201/247 ms | 198/241 ms | 0 |
| prod (6 CPUs), 100 clients, after fixes | 465–515 req/s | 52–86/173–237 ms | 54–81/320–352 ms | 0 |

The prod p99 of ~1.4 s was caused by stalls on the network path (all clients at once, server log without slow requests).
Fixed bottlenecks:
- `autogen_stats` is written only after the commit in its own transaction; otherwise everyone waits for the same row (especially special questions).
- App DB pool at least 16 connections (pgx default = CPU count, only 6 on prod).
- Bench with a keep-alive transport (the default keeps only 2 connections per host → constant TLS handshakes).
