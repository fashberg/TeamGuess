# TeamGuess – How-to

Operations manual for running TeamGuess on a k3s single node (examples use `teamguess.example.com` on the node `k3s.example.com`) and for local development.
Credentials live exclusively in `.secrets/` (gitignored) – never commit them.

> **New installations:** use the Docker Compose setup or the Helm chart described in [DEPLOY.md](DEPLOY.md)
> (prebuilt images on GHCR, upgrades, backup/restore, migrating an existing `deploy/k8s` installation to Helm).
> Sections 3 and 8 below document the older script-based `deploy/k8s` installation; the operational sections
> (admins, SSO, tenants, `kubectl` administration, troubleshooting) apply to every installation.

## Contents
1. [Overview](#1-overview)
2. [Local development](#2-local-development)
3. [Setting up the cluster (one-time)](#3-setting-up-the-cluster-one-time)
4. [First admin & login on prod](#4-first-admin--login-on-prod)
5. [SSO with Microsoft Entra ID](#5-sso-with-microsoft-entra-id)
6. [Importing employees](#6-importing-employees)
7. [Managing tenants](#7-managing-tenants)
8. [Rolling out updates](#8-rolling-out-updates)
9. [Remote administration with `bin/ktg`](#9-remote-administration-with-binktg)
10. [Troubleshooting](#10-troubleshooting)

---

## 1. Overview

| Component | Where |
|---|---|
| Web (Next.js) | Deployment `teamguess-web`, port 1337 |
| API + worker (Go) | Deployment `teamguess-api`, port 8080, photos on volume `teamguess-media` (`/data/media`) |
| Database | StatefulSet `postgres` (volume 10 Gi) |
| Sessions/leaderboards | Deployment `redis` |
| Ingress | `INGRESS_CLASS` per target: `nginx` or `traefik` (k3s default); TLS via cert-manager / Let's Encrypt |
| Images | `<REGISTRY>/teamguess-{api,web}` (e.g. a private Harbor project), or imported into k3s via ssh |
| Namespace | `teamguess` |

Files in the repo:

| File | Purpose |
|---|---|
| `deploy/k8s/01-namespace-access.sh` | Namespace, remote access (token + kubeconfig), firewall |
| `deploy/k8s/02-setup.sh` | Initial setup or update of all resources (idempotent) |
| `deploy/k8s/03-images.sh` | Build images and push them to the registry |
| `bin/ktg` | `kubectl` with the TeamGuess kubeconfig from `.secrets/` |
| `deploy/targets/example.env` | Template for a target file (copy to `.secrets/targets/<target>.env`) |
| `.secrets/targets/<target>.env` | Your installation(s): host, mode, registry, imprint … (gitignored) |
| `.secrets/<HARBOR_ENV>` | Registry robot account (`HARBOR_USER`, `HARBOR_PASSWORD`) |
| `.secrets/<KUBECONFIG_FILE>`, `.secrets/k8s-<target>.env` | Remote access to the namespace |

---

## 2. Local development

Requirements: Docker, Go ≥ 1.22, Node 20, pnpm (`corepack enable` or `npm i -g pnpm@9`).

```bash
make infra   # Postgres :55432, Redis :56380, Mailpit :1025/:8025
make seed    # Demo GmbH (250 people, ~12 % without photo) + Acme Corp
make api     # API + worker on :8080 (DEV_AUTH=true)
make web     # frontend on http://localhost:1337
make test    # Go tests + TypeScript check
make e2e     # Playwright (mobile viewport) against the running app
make reset   # wipe DB + Redis and re-seed
```

- Photos are stored locally in `backend/data/media` (like on the volume in the cluster). Uploaded profile photos keep their
  original next to the square (`<key>.orig.jpg` + crop sidecar `<key>.crop.json`) for re-cropping; photos uploaded before
  that have no original ("Original nicht vorhanden – neu hochladen").
- Family import (`server import-family <slug> < tree.json`): photos get an original and a centered crop. A person entry
  with `"photoReplace": true` also replaces an existing photo **without** original (re-import of photos stored earlier);
  photos that already have an original are left alone (re-crop them in the app). The CLI prints `photos N (replaced M)`.
- **Local login:** `http://localhost:1337/login/local` → developer login (pick a person) or admin login.
- **Seed admins** (password `TeamGuess-Admin-2026`, TOTP on first login): `admin@demo.teamguess.local` (platform admin), `lena.albrecht@demo.teamguess.local` (org admin of Demo).
- AI: the seed configures the fake provider; real providers under Admin → AI settings.
- Local age/gender estimation of profile photos (package `backend/internal/face`): model + ONNX Runtime library are
  vendored in `backend/third_party/agegender/` (sources, licences, checksums, update script: its `README.md`), so nothing
  needs to be fetched. The API reads them from `FACE_MODEL_DIR` (default `./third_party/agegender`, i.e. start the API
  from `backend/`; image: `/opt/face`). The backend is built with cgo (needs gcc locally); with `CGO_ENABLED=0` or
  without the files the feature is simply off. Models: FairFace ViT age + gender (int8 ONNX) and the YuNet face
  detector (automatic crop). They are loaded on first use and released after 5 min idle; loaded they need ~400–550 MB
  RAM, hence the API memory limit of 1Gi in `40-api.yaml`.

---

## Targets (multiple installations)

Each installation has a file `.secrets/targets/<target>.env` (gitignored; template: `deploy/targets/example.env` – namespace, host, registry, names of the secret files in `.secrets/`, imprint). All scripts and `bin/ktg` read `TARGET` (without it, the only file in `.secrets/targets/` is used). Example:

| Target | Host | Mode | Secrets in `.secrets/` |
|---|---|---|---|
| `example` | teamguess.example.com | single host, `TENANT=example` | `registry.env`, `teamguess.kubeconfig` |
| `public` | teamguess.app | subdomain mode, demo tenants | `registry-public.env`, `teamguess-public.kubeconfig` |

On the node, `01-namespace-access.sh` and `02-setup.sh` detect the target from the hostname (`NODE=` in the target file). Examples: `bash deploy/k8s/01-namespace-access.sh` (on the node), `TARGETS="example public" ./deploy/k8s/03-images.sh`, `TARGET=public bin/ktg get pods`.

### Subdomain mode (e.g. teamguess.app)

`BASE_DOMAIN` in the target file (passed to the API and web containers) switches an installation from **single mode**
(empty: one host, `/login/<slug>`) to **subdomain mode** (e.g. `BASE_DOMAIN=teamguess.app`):

| Host | Serves |
|---|---|
| `teamguess.app` | public product landing page (no login, no app) |
| `www.teamguess.app` | 301 → `https://teamguess.app` |
| `admin.teamguess.app` | platform console, sign-in for platform admins only (password + TOTP or passkey; tenant admins get `admin_only`) → `/admin` (tenants, settings, AI, logs, statistics; no game); "Open ↗" on a tenant signs you into its host as platform admin; SSO setup and all tenant work happen on the tenant host |
| `<slug>.teamguess.app` | the tenant `<slug>`: `/login` shows its login directly; unknown slug → "team not found" |

- Every host has its own session (host-only cookie). A session of another tenant counts as not logged in on a tenant
  host; the admin host only accepts admin roles; the landing page never has a session.
- Reserved slugs (never tenants): `www, admin, api, app, mail, static, assets, cdn, status, help`.
- Links built by the API (invites, referral links, email login links, SSO info, Entra redirects) use
  `https://<slug>.teamguess.app` resp. the requesting host.
- Org admins and moderators use `/admin` on their own tenant host after a normal sign-in; platform admins use `admin.<base>` and open tenants from there (or sign in on the tenant host with an account whose email is in `SUPER_ADMIN_EMAILS` and has been verified once by email code/invitation/Entra).

**One-time setup for a subdomain target:**

1. **DNS:** `A`/`AAAA` records for `teamguess.app` **and** `*.teamguess.app` → node IP.
2. **DNS-01 Issuer** (wildcard certificates need DNS-01; the zone lives in Google Cloud DNS). Create a GCP service account
   with role `DNS Administrator` (`roles/dns.admin`) on the DNS project, download a JSON key and create the Issuer
   (name = `WILDCARD_ISSUER` from the target file):

   ```bash
   TARGET=public bin/ktg create secret generic clouddns-dns01 --from-file=key.json=<downloaded-key>.json
   cat <<'YAML' | TARGET=public bin/ktg apply -f -
   apiVersion: cert-manager.io/v1
   kind: Issuer
   metadata: { name: letsencrypt-dns01 }
   spec:
     acme:
       server: https://acme-v02.api.letsencrypt.org/directory
       email: admin@example.com
       privateKeySecretRef: { name: letsencrypt-dns01 }
       solvers:
         - dns01:
             cloudDNS:
               project: <gcp-project-id>
               serviceAccountSecretRef: { name: clouddns-dns01, key: key.json }
   YAML
   ```

   Delete the downloaded key file afterwards (or keep it only in `.secrets/`).
3. `TARGET=public ./deploy/k8s/04-deploy.sh` – with `BASE_DOMAIN` set it applies `06-certificate.yaml`
   (Certificate `teamguess-wildcard` for `<base>` + `*.<base>`, secret `teamguess-wildcard-tls`) and
   `60-ingress-subdomains.yaml` (hosts `<base>`, `www.<base>`, `*.<base>`) instead of `60-ingress.yaml`.
   Then `TARGET=public bin/ktg rollout restart deploy/teamguess-api` (the ConfigMap with `BASE_DOMAIN` does not
   restart the API by itself). Check: `TARGET=public bin/ktg describe certificate teamguess-wildcard`.
4. **Entra:** every tenant signs in on its own host → register `https://<slug>.teamguess.app/api/auth/entra/callback`
   as redirect URI (the SSO wizard shows the exact value) and `https://<slug>.teamguess.app/login` as front-channel logout.
5. Bench against a subdomain target: `-base https://loadtest.teamguess.app` (the base host is the landing page).

**Local test:** `*.lvh.me` resolves to 127.0.0.1. Start the API with `BASE_DOMAIN=lvh.me PUBLIC_URL=http://lvh.me:1337`
and the web with `BASE_DOMAIN=lvh.me`, then open `http://demo.lvh.me:1337` (tenant), `http://admin.lvh.me:1337`
(admin login) or `http://lvh.me:1337` (landing page). Single mode stays the local default.

## 3. Setting up the cluster (one-time)

> Script-based `deploy/k8s` setup. Helm alternative (recommended for new clusters): [DEPLOY.md → Helm](DEPLOY.md#helm).

On the server as root, in the repo (e.g. `/opt/teamguess`, with `.secrets/` incl. `.secrets/targets/<target>.env` copied over):

```bash
git pull
./deploy/k8s/01-namespace-access.sh   # namespace, token, kubeconfig → .secrets/, firewall
./deploy/k8s/02-setup.sh              # cert-manager issuer, secrets, Postgres, Redis, API, web, ingress
```

Requirements:
- DNS `teamguess.example.com` → server (A/AAAA records), ports 80/443 open (Let's Encrypt).
- `.secrets/<HARBOR_ENV>` present on the server – `02-setup.sh` creates the pull secret `teamguess-registry` from it
  and attaches it to the ServiceAccount `default` (the Harbor project is private).
- Optional variables for `02-setup.sh`: `HOST`, `ACME_EMAIL`, `DB_SIZE`, `MEDIA_SIZE`, `TAG`, `ENTRA_CLIENT_ID`,
  `ENTRA_CLIENT_SECRET` (central app), `SUPER_ADMIN_EMAILS`.
- The secrets (DB passwords, `ENCRYPTION_KEY`) are generated randomly on the first run and preserved on
  subsequent runs. **Back up `ENCRYPTION_KEY`** – it encrypts API keys and Entra secrets in the DB:
  ```bash
  bin/ktg get secret teamguess-secrets -o jsonpath='{.data.ENCRYPTION_KEY}' | base64 -d
  ```

### Getting remote access onto your own PC

```bash
cd ~/TeamGuess
scp root@k3s.example.com:/opt/teamguess/.secrets/{teamguess.kubeconfig,k8s-example.env} .secrets/
bin/ktg get pods
```

The access has admin rights **only in the namespace `teamguess`** (plus read access to IngressClass/StorageClass/ClusterIssuer).
Cluster-wide changes (e.g. ClusterIssuer) can only be made on the server as root.

### Firewall / admin IPs

Port 6443 is open only to the admin addresses (default in `01-namespace-access.sh`):
`62.245.204.234`, `62.216.207.77`, `2001:a61:340d:3201::/64`. To allow a new address:

```bash
ADMIN_IPS="62.245.204.234 62.216.207.77 2001:a61:340d:3201::/64 <new-ip>" ./deploy/k8s/01-namespace-access.sh
```

Note: the PC prefers to connect via **IPv6** (the server has an AAAA record). The IPv6 prefix at home can
change – current address: `curl -6 ifconfig.me`, IPv4: `curl -4 ifconfig.me`.

---

## 4. First admin & login on prod

Prod starts without tenants and without an admin. Create the first platform admin (from your own PC):

```bash
bin/ktg exec deploy/teamguess-api -- /server create-admin admin@example.com "Example Corp"
```

- Creates the tenant **Example Corp** (login domain taken from the email: `example.com`) and the platform admin.
- The password is printed **once**. Running it again sets a new password (TOTP then has to be set up again).
- With the real company address, the admin account is automatically merged with the Entra account on a later
  import/SSO login (same email/UPN).

**Login:** `https://teamguess.example.com/login/local` → tab "Admin login" → email + password → on first login
set up TOTP (QR code with Microsoft Authenticator or similar). `/login/local` never redirects to SSO – not even
in single-tenant mode (`TENANT` set).

More admins: Admin → Tenants → "Invite admin" (platform admins only). The invitation link is valid for 7 days;
the invited person sets a password and sets up TOTP.

---

## 5. SSO with Microsoft Entra ID

Admin → **SSO & import** guides you through the setup step by step.

### App registration in Entra (entra.microsoft.com → App registrations)

- **Redirect URIs (platform "Web")** – add both:
  - `https://teamguess.example.com/api/auth/entra/callback` (prod)
  - `http://localhost:1337/api/auth/entra/callback` (local)
  - Subdomain mode: `https://<slug>.teamguess.app/api/auth/entra/callback` per tenant (shown in the wizard)
- **API permissions → Delegated (Microsoft Graph):** `openid`, `profile`, `email`, `User.Read`
- **API permissions → Application (Microsoft Graph)**, then "Grant admin consent":
  - `User.Read.All` – required (people, department, location, managers, photos, license status)
  - `GroupMember.Read.All` – for group rules
  - `Organization.Read.All` – for company name and domain verification
- **Certificates & secrets:** create a client secret and copy its **value** (not the secret ID).

### In the wizard

1. Look up the tenant ID via the domain (dropdown with the tenant's domains).
2. Enter client ID and client secret → "Save & test connection".
   The checklist shows each permission with ✓/✗; the admin consent link opens in a new window (copyable).
3. Green → "Next" to the import rules.

**Login link without entering an email:** `https://teamguess.example.com/login/example-corp` (copyable in the tenant tab and in the wizard).
In single-tenant mode (env `TENANT=<slug>` in `deploy/targets/<target>.env`, applied to the API ConfigMap) `/login` also leads straight to the Microsoft login.

By default only **imported** people may sign in via SSO ("Allow sign-in without prior import" in the wizard).

---

## 6. Importing employees

Admin → SSO & import → **Import rules**:

- **Resources** (not imported by default): disabled accounts (room/equipment mailboxes), accounts without a license
  (shared mailboxes, Wi-Fi/service accounts), accounts without first and last name. Can be enabled with the "Include …" switches.
- **Mode:** "Import everyone (with exceptions)" or "Only people matching a rule".
- **Rules:** conditions within a rule = AND, values of a condition = OR, multiple rules = OR.
  - Fields: group, location, department, position, name, email/UPN
  - Operators: is, starts with, ends with, contains (each also negated)
  - Examples: location is "München" OR "Zürich" AND department is "Vertrieb" · exclude: name ends with "(extern)"
- Below is the list of **all employees** (last name, first name, mail, department, title, location) with a filter and the reason
  why someone is not imported.
- **Preview:** "Admin opt-out" per person (the person appears in no question and does not play).
- **Import:** the status is shown live; afterwards the sync runs automatically every day at 7:30 and 19:30 (tenant local time). After each import, the directory cache, lifecycle and special questions are recalculated (AI suggestions only when data changed).
  Accounts that no longer match are deactivated, not deleted.

Generated initials placeholder images from Entra are detected and not used as photos.

### Tenants without SSO (manual sign-in)

People come from the XLSX import (Admin → SSO & import) or are **added by hand**: Admin → Users → **"Add person"**
(org admins for their tenant, platform admins for the selected tenant; not for moderators, SSO or demo tenants).

- Fields as in the profile (first/last name, title, department(s) with the tenant's separator, location, optional start date,
  optional manager), **email optional**, role employee / player / moderator / org admin (org admin: platform admins only).
  Plan limits apply (people records and the role's seat → `403 plan_limit`); an email must be unique in the tenant (`409 email_exists`).
- The entered values are the person's source data (imported snapshot, source "manual"), not overrides.
- **Invitation** (checkbox, only with an email and role player or higher): a mail "<Admin> hat dich zu TeamGuess (<Tenant>)
  eingeladen" (German/English per the admin's UI language) with a button to a **personal one-time link**
  (`https://<slug>.<base>/invite/<token>` or `PUBLIC_URL/invite/<token>`). The page shows tenant + name; the person sets a
  password and is signed in right away – **no extra email code** (the link came by email, so the address counts as verified).
  First-login effects are those of a normal first login (first login mark, unlock, tenant invite code from the `tg_ref`
  cookie, family "Wer bist du?" onboarding). Admin roles still enroll TOTP afterwards. The link is valid for **14 days** and
  works once; re-sending (envelope icon in the user row, max. 5 per person and hour) invalidates the previous link. An already
  used link shows "Link bereits benutzt – bitte normal anmelden" with a button to the login, an expired one asks to request a
  new invitation from the admin. Tokens are 256-bit random, stored only as SHA-256 hash (table `invitations`, shared with the
  admin invitations); `GET/POST /api/auth/invite/{token}` are rate-limited (60 GET / 20 POST per IP and 15 min, 10 POST per
  token) and, in subdomain mode, only accepted on the tenant's own host (`403 wrong_host`). Errors: `404 invite_invalid`
  (unknown/replaced), `410 invite_used` / `410 invite_expired` (+ `loginUrl`), `403 account_disabled` / `tenant_inactive`.
  Without SMTP the person is still created and the dialog shows the tenant login link (`…/login?first=1&email=…`, the
  self-service first sign-in with an email code) to share by hand.
- **Without email** the person gets an internal placeholder address (`nomail-…@noemail.invalid`, never shown or mailed): they
  appear in the game but can't sign in until an admin enters a real address (pencil icon → profile). Note: an XLSX import with
  "deactivate missing" also deactivates people added by hand who are not in the file.
- API: `POST /api/admin/users?tenant=` `{givenName, surname, email?, jobTitle, department, location, hireDate?, managerId?, role,
  invite, lang}` → `201 {user, invited, inviteError?, loginUrl?}` (`inviteError`: `smtp_not_configured` | `mail_failed`;
  `400 sso_tenant` for SSO tenants); `POST /api/admin/users/{id}/invite?tenant=` `{lang?}` → `{invited, inviteError?, email, loginUrl}`
  (`400 no_email` / `invite_not_possible`, `429 rate_limited`). Audit log lines: `audit: person added`, `audit: invitation sent`.
  `copyLink: true` (instead of `invite`) returns the personal invitation link as `link` (same token, rate limit and audit
  line `audit: invitation link created`).
- **Family tenants** (`api/admin_family_user.go`): the dialog first asks **"Neue Person"** or **"Vorhandenes Familienmitglied"**;
  every login created here is linked to a family person. *Existing:* `{familyPersonId, email, role, invite|copyLink}` – the person
  must be alive, no pet, not excluded and without a used login (`409 not_invitable` / `already_has_login`; an unused login of the
  person is reused with the new address and role); no new person, only the role's seat is checked; the invitation token carries
  the person (like `POST /api/family/persons/{id}/invite`). *New:* name + optional `familyGender` and first relation
  `familyRelation: {kind, otherId, married?, status?, half?, force?}` ("the new person is <kind> of otherId", validated like the
  admin add-person flow, not moderated, no points; soft rule violations → 409 + "Trotzdem speichern" = `force`). Admin → Users
  shows the linked person per row (`familyPerson: {id, name}`); the admin person list carries `loginUsed`.

---

## 7. Managing tenants

Admin → **Tenants** (name and **slug**: the platform admin can enter the slug when creating the tenant – 2–40 characters
`a–z 0–9 -`, unique (`409 slug_exists`), reserved slugs such as `local`, `admin`, `api`, `www`, `help` are rejected with
`slug_reserved`; empty = derived from the name with a numeric suffix on collision. **The slug can never be changed afterwards**,
not even by platform admins (`400 slug_immutable`) – it is part of every login link/subdomain):

- **Skin:** default skin of the tenant – "Default (TeamGuess)", "Retro Arcade", "Notebook", "Glass", "Rocket" (kids), "Slate" or the private
  "Company" skin (the tenant's own CI from an uploaded brand package, see "Company skin" below); each light & dark. **"Allow all skins"** lets
  players choose any public skin in their settings; switch it off and tick the skins players may choose (the default is
  always included). Private skins (company CI, marked "Private skin") are never part of "all skins" and can only be
  allowed/assigned by platform admins; org admins may change the default and the allowed list but cannot add a private
  skin. A player's stored choice that is no longer allowed falls back to the tenant default. Children starting in kids
  mode get "Rocket" automatically unless they picked a skin or the allowed list excludes it.
- **Email domains:** determine which tenant is found on email login (platform admin only).
- **Profile link:** target of the "Edit" button in the profile (empty = Microsoft profile, e.g. Personio).
- **AI settings:** global or per tenant (provider, model, endpoint, key, test image checking).
- **User data** (Admin → "User data" tab next to "Users", `/admin/userdata`; company tenants; org admins for their own tenant): all people with all data fields, search,
  sort, paging. **Override** fixes wrong directory data (e.g. a wrong "with the company since" date from Entra): tick the
  field, enter the value, save. Overrides win over the Graph sync, the XLSX import and self-edits; untick the field to go back
  to the imported value (applies immediately, the last imported values are stored in `users.imported`). Photo: upload/remove/
  "keep current photo" apply immediately; the sync never replaces an overridden photo. API: `GET /api/admin/tenants/{id}/userdata`,
  `GET|PUT /api/admin/users/{id}/overrides?tenant=`, `POST|PUT /api/admin/users/{id}/overrides/photo?tenant=`.
- **Invite link** (button on the tenant card; org admins for their own tenant): one tenant-wide link
  (`<login url>?ref=<code>`) for a company-wide mail or Teams post. It unlocks like a personal invitation (closed mode:
  employee → player; manual tenants: may register with any address – even without "allow new users" – unless a
  domain filter is set and the address doesn't match) but never credits referral points. "Regenerate"
  invalidates the old link, "Revoke" disables it. API: `GET|POST|DELETE /api/admin/tenants/{id}/invite-link`.
- **Lobby screen** (button "Lobby screen" on the tenant card; org admins for their own tenant): a non-interactive
  dashboard for a portrait 9:16 kiosk display (1080×1920 canvas, letterboxed on other formats, cursor hidden) at
  `<tenant URL>/<slug>/dashboard/?authcode=<code>` (single mode: `PUBLIC_URL/<slug>/dashboard/…`, subdomain mode:
  `https://<slug>.<base>/<slug>/dashboard/…`). The link is the only credential: a 43-character random code, stored as a
  SHA-256 hash (`lobby_links`, one per tenant), so the full link is shown only right after creating/rotating – copy it
  then. It grants exactly `GET /api/lobby/{slug}` (header `X-Lobby-Code`, 240 requests/hour per IP) plus the photos of
  that response via short-lived handles (`/api/lobby/{slug}/media/{loop}/{n}`, Redis, 3 h) – no session, no other API.
  Rotating replaces the link immediately, deleting stops every screen; both are audit-logged (critical).
  Loop (always exactly 160 s, then repeats with fresh data fetched during the outro): intro 10 s → top scorers this
  week (since Monday) 15 s → top scorers overall 15 s (no overall board yet → the week board stays 30 s) → 5 quiz
  questions, each 15 s with a countdown + 5 s reveal → join QR code 20 s (fewer questions → the outro gets the rest); a small "Play live at" strip with the QR code (tenant login URL) is visible in all other scenes. Defaults:
  English and dark; `&lang=de` and `&theme=light` override them. API errors keep the last data; the page reloads after a
  deployment or every 6 hours. Quiz content: 3 general questions (active company questions alternating with special
  questions) and 2 automatic questions generated as if a random active player were playing (only for variety – the
  player is never shown); questions addressing the player ("du/dein", "you/your") are skipped. Nothing is written
  (no question instances, no stats). People hidden from the leaderboards or opted out never appear (leaderboards,
  questions, answers, reveals). API: `GET|POST|DELETE /api/admin/tenants/{id}/lobby-link`.
- **Status:** *Active* (everyone – employees become players on their first sign-in), *Closed mode* (`invite`: invited
  people only; players may invite colleagues with their personal link), *Closed beta* (`beta`: like closed mode, but only
  admins invite – admin invitations and the tenant invite link; players' personal links don't unlock anyone, their invite
  card is greyed out and invite to-dos are hidden), *Inactive* (nobody can sign in except platform admins).
- **Plan** (platform admin only; org admins see it read-only): Free / Basic / Pro / Unlimited – limits for players,
  moderators, admins, people records, monthly AI requests, questions per day and Entra SSO (table: REFERENCE.md "Plans",
  definitions: `backend/internal/plans/plans.go`). The tenant card shows the usage per limit ("Players 4/5 …", red = over
  the limit after a downgrade – nothing is ever removed, only new additions are blocked with `403 plan_limit`). "AI per month
  (override)" replaces the plan's monthly AI quota for this tenant (empty = plan default); the counter lives in Redis
  (`aim:<tenant>:<yyyymm>`, tenant time zone). New tenants start on Free; migrated tenants are Unlimited. Free/Basic have no
  Entra SSO/Graph sync – switch such tenants to manual sign-in or upgrade to Pro.
- **Roles** (Admin → Users): employee → player → **moderator** (plays, and in the admin area may only moderate
  questions, manage company questions/suggestions and see the overview) → org admin → platform admin.
  Org admins assign/remove the moderator role; only platform admins appoint admins.
- **Demo tenant** (switch "Demo tenant", platform admin only; org admins see it read-only): the login page only shows a big
  **"Enter demo"** button – no SSO, no email form. `POST /api/auth/demo/enter` (host-aware like the other logins, 10 per IP and
  hour, `429 rate_limited`; not limited with `DEV_AUTH`) creates an anonymous guest player ("Gast 4821" / "Guest 4821", no
  email, no photo, `users.guest`) and signs them in. Guests appear on leaderboards but never in questions (not as subject,
  answer or distractor, not in the people search), may only create general questions. A guest session ends **60 minutes** after entering (absolute); the
  `demo_guests` job (every 5 minutes) then purges the guest incl. game data, own questions and uploaded files. All guests
  share **one daily AI pool of 25 requests** (`tenants.demo_ai_used`, max. 5 per guest, refilled by the nightly reset);
  when it is used up, translation previews return `429 ai_pool_exhausted` and new questions go to
  manual review (reason `demo_ai_pool`). While answering, a **hint lamp** lights up on the correct answer after 3 s (the
  question view carries `hint: {index, afterMs}` – only for demo tenants). Card buttons (platform admin): **Generate demo
  data** (`POST /api/admin/tenants/{id}/demo-data`: ~120 fictional colleagues with departments, titles, managers, locations,
  hire dates, embedded AI-generated portraits of fictional people and a few own questions; re-running replaces the previous demo
  people, guests stay; it also drops the reset snapshot, so the next nightly reset snapshots the new data) and **Reset AI
  quota** (`POST /api/admin/tenants/{id}/demo-ai/reset`).
  **Vandalism protection and nightly reset** (see REFERENCE.md "Demo tenants"): guests/players can't invite, chat, set
  credentials, connect AI assistants or edit/delete family persons (`403 demo_forbidden`), uploads are limited to 1 MB,
  content creation is rate-limited, no email or push leaves a demo tenant. Every night between 4 and 6 h (tenant time) the
  `demo_reset` job restores the seeded state from the snapshot `_demo/<tenant id>.zip` in the media storage (created
  automatically on the first run / after a deploy with a new build by wiping the tenant and generating the dataset again).
  There is no button for an immediate reset ("Generate demo data" regenerates the dataset and drops the snapshot; the next
  nightly reset snapshots the new state). Logs: `audit: demo tenant reset`, `audit: demo guests purged`.
  **Setting up `demo.teamguess.app`** (subdomain mode): on `admin.teamguess.app` create a tenant with slug `demo`
  (no email domains, status "active – all"), switch on "Demo tenant", save, then "Generate demo data". The demo is then live
  at `https://demo.teamguess.app`. Locally: create e.g. slug `guestdemo` and open
  `http://localhost:1337/login/guestdemo` (the seeded "Demo GmbH" with slug `demo` is a normal tenant).
  **Setting up `familydemo.teamguess.app`:** create a tenant with slug `familydemo`, edition **Family** (status "invite",
  sign-in is always manual), plan **Basic** (the demo family has 35 people records: 32 persons + 3 pets; Free allows 100
  for family tenants too), switch on "Demo tenant", save, then "Generate demo data" – for family tenants this creates the
  fixed demo family (`seed.GenerateDemoFamily`: Brandt/Weber/Hoffmann over 4 generations incl. divorce/remarriage,
  half-siblings, godparents, an unmarried couple, a single parent and pets; three adults get `@example.com` logins).
  Re-running replaces all persons with source `demo`; guests stay. Locally the same with e.g. slug `famdemo`.
- **Legal notice via `IMPRINT` / `IMPRINT_EMAIL`:** the API ConfigMap variables (from the target env file) set the
  imprint shown on the product website (`/privacy-impress.html`): `IMPRINT` = lines separated by `|`
  (e.g. `Jane Doe|Main Street 1|12345 City`), `IMPRINT_EMAIL` = contact address. Empty = no imprint block; the privacy
  notices then name the first imprint line, the operator set in the platform privacy settings, or a neutral phrase.
- **Demo tenants via `DEMO_TENANTS` (no clicking needed):** the API ConfigMap variable `DEMO_TENANTS` lists entries
  `slug:edition[:dataset]`; on every API start missing tenants are created (demo switch on, unlimited plan) and filled once
  (`seed.EnsureDemoTenants`, idempotent – an existing tenant with data is left alone). Datasets: empty = default demo data
  (company: ~120 fictional colleagues, family: the Brandt family), `paper` (company only: **Hillcrest Paper Co. (Demo)** –
  an invented regional paper wholesaler: 26 people in Millbrook, the Harbor City regional office and the rival Ashford
  branch with departments, titles, managers, hire dates, 16 own questions and 14 company questions) and `toon` (family
  only: **Familie Pickleton aus Puddington (Demo)** – a cartoon-style family over three generations with neighbours,
  friends, colleagues and bosses: 26 persons + 5 pets, logins for Rupert, Clementine and Hattie). Both get original
  illustrated avatars rendered at seed time (`internal/avatar`) and are reachable only via their link
  (`hillcrest.<base>`, `pickleton.<base>`), not via the landing page. Example:
  `demo:company,familydemo:family,hillcrest:company:paper,pickleton:family:toon`. Unknown datasets (e.g. the removed
  `office`/`simpsons` of older configs) are skipped with a warning.
  Note: "Generate demo data" on such a tenant's card regenerates the *default* data (random colleagues / Brandt family);
  to get an illustrated dataset back, delete the tenant and restart the API.
- **Family tenants (any):** created like other tenants with edition "Family". Persons can be imported via
  Admin → XLSX import (family template: sheet "Personen", base data only) or added by admins
  (`/api/admin/family/persons`, no points) and by players on their profile/family screens (+100/+50 points).
  Imported persons don't need to be linked by hand: on the first login members are asked "Bist du …?" for persons
  with their name and can claim them themselves – also persons linked to an imported login that has never been used
  (that unused account is then deleted; audit log line `family person claimed (merged unused login)`).
- **Export/import a tenant (backup, moving between installations):** platform admins have "Exportieren (ZIP)" and
  "Importieren (ersetzt alle Daten)" on every tenant card. To move a tenant, create the tenant on the new installation
  first (same edition; configure slug, domains, SSO and plan there), then import the ZIP into it – the import replaces all
  of its people/game data but keeps its identity and settings for access. Passwords aren't transferred (users sign in by
  email code / password reset). Upload limit: `TENANT_IMPORT_MAX_MB` (API, default 1024); with ingress-nginx the extra
  Ingress `teamguess-tenant-transfer` (in `60-ingress*.yaml`) allows bodies up to 1100 MB on `/api/admin/tenants` only.
  Traefik has no body limit and doesn't buffer, but its entrypoints cut off request reading after `readTimeout`
  (Traefik v3 default 60 s) – for slow uploads of large ZIPs raise it cluster-wide (k3s: `HelmChartConfig` for
  `traefik` in `kube-system`, `ports.websecure.transport.respondingTimeouts.readTimeout`, cluster-admin).
  Details and the per-table decisions: REFERENCE.md "Tenant backup & restore".

---

### Connecting an AI assistant (MCP)

Every family and company tenant (company: moderators and admins only) has an MCP server at `https://<tenant host>/api/mcp` (also reachable as `https://<tenant host>/mcp` or just `https://<tenant host>`; e.g. `https://<slug>.teamguess.app/api/mcp`;
single-tenant mode: `https://<PUBLIC_URL host>/api/mcp`). Users find the URL under **Settings → Verbundene
KI-Assistenten**, where they can also disconnect assistants. Demo tenants don't offer it (404); company players are
refused (`mcp_staff_only`). Company staff get user data tools (search, view, override directory values – admins) and
the moderation tools; family accounts the family tools.

- **Claude (claude.ai / Claude Desktop):** Settings → Connectors → *Add custom connector* → paste the URL → *Connect*.
  The browser opens the TeamGuess consent page (sign in if needed) → *Erlauben*.
- **Claude Code:** `claude mcp add --transport http teamguess https://<slug>.teamguess.app/api/mcp`, then `/mcp` in
  Claude Code → *Authenticate* (opens the browser for the consent; the callback goes to a localhost port).
- **Other clients:** any MCP client with OAuth 2.1 + dynamic client registration works; clients without DCR are not
  supported.

Routing: the OAuth metadata lives at the host root (`/.well-known/oauth-protected-resource[/api/mcp]`,
`/.well-known/oauth-authorization-server`). Both ingress manifests route these two path prefixes straight to the API
(apply the updated `60-ingress*.yaml`); locally the web app's same-origin proxy (`web/src/middleware.ts`, upstream `API_URL`) forwards them. Quick check:
`curl https://<tenant host>/.well-known/oauth-protected-resource/api/mcp` → JSON with `resource` = the MCP URL, and
`curl -i -X POST https://<tenant host>/api/mcp` → `401` with a `WWW-Authenticate: Bearer resource_metadata=…` header.
Audit log entries: `audit: ai assistant access granted (mcp)` / `… revoked …` / `oauth … replayed, grant revoked`.

## 8. Rolling out updates

> Helm installations: `helm upgrade` – see [DEPLOY.md → Upgrades](DEPLOY.md#upgrades). Docker Compose:
> `docker compose pull && docker compose up -d`. Images from CI: [DEPLOY.md → Images](DEPLOY.md#images-and-automatic-rebuilds).

From your own PC (Docker login to the registry happens automatically via `.secrets/<HARBOR_ENV>`):

```bash
./deploy/k8s/03-images.sh                                   # builds + pushes :<git-commit> and :latest
bin/ktg rollout restart deploy/teamguess-api deploy/teamguess-web
bin/ktg rollout status deploy/teamguess-api
```

- Migrations run automatically when the API starts.
- **Zero downtime:** API and web use `RollingUpdate` with `maxSurge: 1, maxUnavailable: 0`. The new pod starts
  next to the old one and only receives traffic once its readiness probe is green (API: `/readyz` checks Postgres +
  Redis; web: `/login`). Only then is the old pod terminated:
  - API: after SIGTERM, `/readyz` immediately returns 503, the server keeps serving for ~5 s (until the pod is removed
    from the endpoints; the distroless image has no `sleep` for a preStop hook) and then finishes in-flight requests
    for at most 20 s. Workers stop picking up new jobs on SIGTERM; running jobs finish or are rescheduled with
    backoff. `terminationGracePeriodSeconds: 30`.
  - Web: `preStop: sleep 5`, then Next.js exits.
  - The media volume is RWO (hostpath): RWO applies per node, so on single-node k3s both pods may briefly mount it
    together. Jobs do not run twice during the overlap (Postgres queue: `dedupe_key` +
    `FOR UPDATE SKIP LOCKED`).
  - **Migrations must be backward compatible** (additive only): the old pod briefly runs against the new schema.
    Rename/drop columns only once no old code uses them anymore (two releases).
- Manifest changes (`deploy/k8s/manifests/`) are applied by re-running `02-setup.sh` on the server – or
  individual files from your own PC (the manifests contain placeholders, hence `envsubst`):

  ```bash
  export NS=teamguess HOST=teamguess.example.com BASE_DOMAIN= WILDCARD_ISSUER= MEDIA_SIZE=10Gi IMAGE_PULL_SECRETS="" \
    TENANT= DEMO_TENANTS= IMPRINT="Jane Doe|Main Street 1|12345 City" IMPRINT_EMAIL=jane@example.com \
    API_IMAGE=registry.example.com/teamguess/teamguess-api:latest WEB_IMAGE=registry.example.com/teamguess/teamguess-web:latest \
    STORAGE_CLASS_LINE="storageClassName: $(bin/ktg get pvc teamguess-media -o jsonpath='{.spec.storageClassName}')"
  V='${NS} ${HOST} ${BASE_DOMAIN} ${WILDCARD_ISSUER} ${MEDIA_SIZE} ${API_IMAGE} ${WEB_IMAGE} ${STORAGE_CLASS_LINE} ${IMAGE_PULL_SECRETS} ${TENANT} ${DEMO_TENANTS} ${IMPRINT} ${IMPRINT_EMAIL}'
  envsubst "$V" < deploy/k8s/manifests/40-api.yaml | bin/ktg apply -f -
  envsubst "$V" < deploy/k8s/manifests/50-web.yaml | bin/ktg apply -f -
  ```

  For subdomain mode set `HOST=teamguess.app BASE_DOMAIN=teamguess.app WILDCARD_ISSUER=letsencrypt-dns01`
  and apply `60-ingress-subdomains.yaml`/`06-certificate.yaml` instead of `60-ingress.yaml`.

  Changed pod templates trigger a rollout by themselves. If the readiness probe points to an endpoint the
  running image does not know yet (e.g. `/readyz`), push the new image first – otherwise the new pod stays
  "not ready" and the old one keeps running (the rollout hangs; `bin/ktg rollout undo deploy/teamguess-api` helps).

---

## 9. Remote administration with `bin/ktg`

```bash
bin/ktg get pods                                  # status
bin/ktg logs deploy/teamguess-api --tail=100 -f    # API/worker log
bin/ktg get certificate                           # TLS (Ready = True)
bin/ktg get events --sort-by=.lastTimestamp       # recent events
bin/ktg exec deploy/teamguess-api -- /server create-admin <email> "<tenant>"
bin/ktg exec deploy/teamguess-api -- /server delete-tenant <slug> <slug>   # like Admin → Tenants → Delete; restart the API afterwards (demo tenants are re-created)
bin/ktg exec -it postgres-0 -- psql -U teamguess teamguess   # database
```

### Log viewer (platform admins)

Besides stdout (`bin/ktg logs …`, unchanged), the API persists every log record ≥ info to the table `system_logs`
(asynchronous batches via the owner pool; with a full queue entries are dropped and the count is reported on stdout as
`system logs: queue full, entries dropped`). Admin → **Logs** (platform admins only, `403` for everyone else) filters by
time, tenant ("none" = platform-wide), level, category (`audit`, `auth`, `request`, `system`), action, user, IP prefix,
free text and "critical only", shows facet counts and can group by tenant/level/action/category.

- **Retention:** the daily job `logs_cleanup` deletes non-critical rows older than `LOG_RETENTION_DAYS` (default 30)
  and critical audit events older than `AUDIT_RETENTION_DAYS` (default 365); both are set in the API ConfigMap
  (`40-api.yaml`, `0` = keep forever). `LOG_PERSIST=false` turns persisting off (stdout only).
- **Critical rule:** audit events that must be traceable for a long time carry `"critical", true` – deletions/purges of
  people and family persons (also automatic), opt-outs deleting game data, tenant creation/deletion and changes of
  status/plan/slug/sign-in/SSO/domains/secrets, role changes to/from admin roles, admin invitations and login resets,
  super admin logins and account switches, tenant backup/restore, invite link regenerate/revoke, lobby screen link create/rotate/revoke, SMTP/SSO/AI
  provider settings. Everything else (logins, failed logins at level warn, logouts, slow requests, errors …) uses the short
  retention.
- Quick SQL check: `bin/ktg exec -it postgres-0 -- psql -U teamguess teamguess -c "SELECT ts, level, action, tenant_slug FROM system_logs ORDER BY ts DESC LIMIT 20"`.

`bin/kubectl` is the k3s binary (`bin/k3s`, gitignored). To reinstall:
`curl -sSLo bin/k3s https://github.com/k3s-io/k3s/releases/download/v1.31.4+k3s1/k3s && chmod +x bin/k3s && ln -sf k3s bin/kubectl`

---

## 10. Troubleshooting

| Symptom | Cause / fix |
|---|---|
| `ImagePullBackOff`, event `401 Unauthorized` from Harbor | Pull secret missing: re-run `02-setup.sh` with `.secrets/<HARBOR_ENV>` (creates `teamguess-registry` and attaches it to the ServiceAccount `default`). |
| `bin/ktg` timeout | Your IP is not allowed (check IPv4 **and** IPv6) → `ADMIN_IPS=… 01-namespace-access.sh`. |
| `bin/ktg` certificate error | k3s certificate without the hostname → on the server, `/etc/rancher/k3s/config.yaml`: `tls-san: [k3s.example.com]`, `systemctl restart k3s`. |
| `AADSTS50011` (redirect URI mismatch) | Redirect URI for prod/local missing in the app registration (see section 5). |
| `AADSTS7000215` | Secret ID entered instead of the secret **value**. |
| Connection test: `Authorization_RequestDenied` (403) | Application permission missing or admin consent not granted; wait a few minutes after granting. |
| SSO login: "not enabled" | Person not imported (import rules/resource filter) or "sign-in without import" is off. |
| Certificate not `Ready` | DNS does not point to the server or port 80 is closed: `bin/ktg describe certificate teamguess-tls`. |
| 503 right after an update | API is restarting (Recreate) – try again after a few seconds. |
| Admin password/TOTP lost | A platform admin: **Admin → Users** (filter "Show admins only") → lock icon "Reset password & TOTP" → access + sessions invalidated immediately, new invitation link (7 days). Without a platform admin: run `create-admin` again with the same email. |
