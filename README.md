<div align="center">

<img src="web/public/icon.svg" alt="TeamGuess" width="96" height="96">

# TeamGuess

**Get to know the people around you – one quick question at a time.**

A playful, mobile-first web app for companies and families: *Who is this? Who joined first? Which department?
How is Grandma Ida related to little Paul?* – generated live from your directory or your family tree.

[**▶ Try the live demo**](https://teamguess.app) · [Self-hosting](#self-hosting) · [Deployment](docs/DEPLOY.md) · [Documentation](docs/REFERENCE.md) · [Operations](docs/HOWTO.md)

[![License: AGPL v3](https://img.shields.io/badge/license-AGPL--3.0-6c4dff.svg)](LICENSE)
![Go](https://img.shields.io/badge/Go-backend-00ADD8?logo=go&logoColor=white)
![Next.js](https://img.shields.io/badge/Next.js_15-frontend-000000?logo=nextdotjs&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-RLS-4169E1?logo=postgresql&logoColor=white)
![PWA](https://img.shields.io/badge/PWA-installable-ff4d8d)

<br><br>

<img src="docs/screenshots/overview.png" alt="TeamGuess screenshots: home, question, result, leaderboard, family, org chart" width="100%">

<sub>Demo data and portraits are fictional – the portraits are AI-generated and depict no real persons.</sub>

</div>

---

## Why TeamGuess?

New colleagues, remote teams, big families with in-laws you meet twice a year – names and faces slip away.
TeamGuess turns them into a two-minute daily game: four answers, a timer, points, streaks and leaderboards.
Questions are **generated automatically** from Microsoft Entra ID, an uploaded staff list or the family tree,
so there's nothing to prepare – and everybody can add their own questions on top.

## Try it

**[teamguess.app](https://teamguess.app)** is the public instance with demo tenants you can enter as a guest
(no account needed):

| Demo | What you get |
|---|---|
| [demo.teamguess.app](https://demo.teamguess.app) | A fictional company with 250 colleagues, departments, org chart |
| [familydemo.teamguess.app](https://familydemo.teamguess.app) | A fictional family with a tree over four generations |

> **teamguess.app is hosted by Folke Ashberg as a non-profit for friends and family** – there is no sign-up for
> new teams or families. Want TeamGuess for your company, club or family? **[Host it yourself](#self-hosting)** –
> it's open source.

## Features

### 🎮 The game
- **Quick 4-answer questions** with photos, a timer, speed bonus, streaks, levels and fair deductions
- **Question of the day**, **live 1:1 duels** with a shared countdown, and a **lobby screen** for the office TV or the family party
- **Leaderboards** (week, month, all-time, 1:1) and a learning coach that repeats the people you keep mixing up
- **Kids mode** for players under 14 (more time, no deductions, own score) and 14+ filtering of mature questions

### 🏢 Company edition
- Colleagues from **Microsoft Entra ID** (SSO + Graph sync) or a manual directory (XLSX import, self-registration)
- Company page with search, departments and an interactive **org chart**
- Players and admins write their own questions; AI checks quality, translates (DE/EN) and suggests answers

### 👨‍👩‍👧 Family edition
- A **family tree** with persons with or without login (pets included), inferred kinship up to five steps
  ("your mother's cousin"), birthdays, households, GEDCOM export
- Relatives fill in the gaps themselves – with moderation, to-dos and points for every contribution
- **Chat** (1:1 and family groups, encrypted at rest) with web push notifications
- Visibility filter for big families with several branches

### 🛠 For operators
- **Multi-tenant** with PostgreSQL row-level security – single-host or subdomain mode (`<tenant>.your-domain`)
- **Skins**: Default, Retro Arcade, Notebook, Glass, Rocket (kids), Slate – plus a **company skin** you can plug
  in without touching the code: upload a brand package (logo, colors, font) per tenant, see [examples/company-skin](examples/company-skin)
- AI providers: Anthropic Claude, OpenAI, Azure OpenAI or local OpenAI-compatible models (Ollama, vLLM, LM Studio) – optional
- **MCP server** per tenant, so assistants like Claude can maintain the family tree or moderate questions
- Plans and limits per tenant, tenant backup/restore and transfer between installations, audit log, GDPR purge
- German and English, light and dark mode, installable as an app (PWA)

## Self-hosting

TeamGuess runs as two containers (Go API + worker, Next.js web) next to PostgreSQL and Redis. Prebuilt images are
published on GHCR – `ghcr.io/fashberg/teamguess-api` and `ghcr.io/fashberg/teamguess-web` (`latest` = main,
**rebuilt weekly with fresh base images** even without code changes; `1.2.3` = releases; `sha-<commit>`).

**Docker Compose** – a single host with automatic HTTPS via Caddy:

```bash
cp -r deploy/compose /opt/teamguess && cd /opt/teamguess
cp .env.example .env    # host name, ACME email, secrets (see docs/DEPLOY.md)
docker compose up -d
```

**Kubernetes / Helm** – single-host or subdomain mode, bundled or external Postgres/Redis:

```bash
helm repo add teamguess https://fashberg.github.io/TeamGuess
helm install teamguess teamguess/teamguess -n teamguess --create-namespace -f my-values.yaml
# or as OCI: helm install teamguess oci://ghcr.io/fashberg/charts/teamguess -f my-values.yaml
```

The full guide – values for both modes, the first platform admin, upgrades, backup/restore and migrating from the
plain manifests in `deploy/k8s` – is in **[docs/DEPLOY.md](docs/DEPLOY.md)**. Day-to-day operations (Entra SSO,
SMTP, tenants, plans, troubleshooting) are covered in **[docs/HOWTO.md](docs/HOWTO.md)**, and everything the app does
in **[docs/REFERENCE.md](docs/REFERENCE.md)**.

### Local development

Requirements: Docker, Go, Node 20, pnpm.

```bash
make infra   # Postgres, Redis, Mailpit via docker compose
make seed    # demo tenants (a company with 250 people with portraits, …)
make api     # API + worker on :8080 (DEV_AUTH=true: pick any person on /login)
make web     # web app on http://localhost:1337
```

Tests: `cd backend && go test -p 1 ./...`, `cd web && npx tsc --noEmit -p .` and Playwright end-to-end tests
(`npx -y pnpm@9.15.9 e2e:prod --workers=1`).

## Tech stack

| Part | Stack |
|---|---|
| Backend | Go (chi, pgx v5, goose), PostgreSQL with row-level security, Redis, custom job queue + scheduler, WebSockets |
| Frontend | Next.js 15 (App Router), React 19, MUI 6, Redux Toolkit / RTK Query, next-intl |
| AI | Anthropic Claude, OpenAI, Azure OpenAI, OpenAI-compatible local models; on-device face/age detection via ONNX |
| Deployment | Docker images on GHCR (weekly rebuilds), Docker Compose + Caddy, Helm chart, GitHub Actions / GitLab CI |

## Contributing

Issues and pull requests are welcome. Please run the checks above before opening a PR; code comments and docs are
written in English, UI texts live in `web/messages/de.json` and `en.json` (always both).
[CLAUDE.md](CLAUDE.md) holds the project conventions (it doubles as the briefing for AI coding assistants).

## License

TeamGuess is free software under the **[GNU Affero General Public License v3.0](LICENSE)**: if you run a
modified version as a service, you have to offer its source code to its users.

Vibecoded with 💖 by Folke Ashberg · songs composed with Suno · demo: [teamguess.app](https://teamguess.app)
