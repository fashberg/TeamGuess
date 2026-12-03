# Deploying TeamGuess

TeamGuess consists of two containers plus two backing services:

| Component | Image / software | Notes |
|---|---|---|
| API + worker | `ghcr.io/fashberg/teamguess-api` | Go, port 8080, runs migrations on start, stores photos/uploads in `STORAGE_DIR` (volume) |
| Web app | `ghcr.io/fashberg/teamguess-web` | Next.js, port 1337, proxies same-origin `/api` calls to `API_URL` (runtime setting) |
| Postgres 16 | `postgres:16-alpine` or your own | two roles: owner `teamguess` (migrations) + `teamguess_app` (row-level security) |
| Redis 7 | `redis:7-alpine` or your own | sessions, leaderboards, realtime fan-out |

A reverse proxy in front routes `/api/*`, `/ws` and `/.well-known/oauth-*` straight to the API (WebSockets,
streaming and large uploads) and everything else to the web app. It must pass `X-Forwarded-Host`/`-Proto` – the API
derives the tenant from the host.

Two deployment paths are maintained:

- **[Docker Compose](#docker-compose)** – one host, Caddy with automatic HTTPS. Simplest for small installations.
- **[Helm](#helm)** – any Kubernetes cluster (k3s included), bundled or external Postgres/Redis, cert-manager.

Operating modes (both paths):

- **Single-host mode** (default): one host name, e.g. `https://teamguess.example.com`; tenants sign in at
  `/login/<slug>`, or set `TENANT=<slug>` so `/login` goes straight to that tenant.
- **Subdomain mode** (`BASE_DOMAIN=teamguess.example.com`): `<base>` = product landing page, `admin.<base>` =
  platform console, `<slug>.<base>` = one host per tenant. Needs wildcard DNS (`<base>` and `*.<base>`) and a
  wildcard TLS certificate, which in turn needs the ACME **DNS-01** challenge.

After the first start, create the first platform admin (prints a password; TOTP is set up on first login):

```bash
docker compose exec api /server create-admin you@example.com "My Company"            # compose
kubectl -n teamguess exec deploy/teamguess-api -- /server create-admin you@example.com "My Company"   # helm
```

Then sign in at `https://<host>/login/local` (subdomain mode: `https://admin.<base>`). Operations (SSO, imports,
tenants, logs): [HOWTO.md](HOWTO.md).

---

## Images and automatic rebuilds

Images are built by GitHub Actions (`.github/workflows/images.yml`) and pushed to GHCR (public, `linux/amd64`;
the API vendors an x86-64 ONNX Runtime for the local face model, so there is no arm64 build):

| Tag | Built from | Changes when |
|---|---|---|
| `latest` | `main` | every push to `main` and every weekly rebuild |
| `1.2.3`, `1.2`, `1` | git tag `v1.2.3` | `1.2` / `1` move to the newest matching release (`1` only from 1.0 on) |
| `sha-<short>` | every build | identifies a commit (a weekly rebuild of the same commit refreshes it) |
| `YYYYMMDD` | weekly rebuild | never (one tag per rebuild) |

- **Weekly security rebuild:** every Monday the images are rebuilt from `main` **without layer cache and with fresh
  base images** (`golang`, `gcr.io/distroless/cc-debian12`, `node:20-alpine` + `apk upgrade`), so OS/base fixes land
  even without code changes. Deployments that follow `latest` get them on the next pull/restart.
- **Pinning:** use a release tag (`1.2.3`) for reproducible, controlled updates; `1.2` gets patch releases. Release
  tags are not rebuilt weekly – upgrade to the next release (or follow a date tag) for base-image fixes.
- Every image carries SBOM + provenance attestations: `gh attestation verify oci://ghcr.io/fashberg/teamguess-api:latest --owner fashberg`.
  A Trivy report (critical/high, fixed only) is uploaded to the repository's code scanning tab; it never blocks a build.
- Building yourself: `docker build -t teamguess-api backend && docker build -t teamguess-web web` – no build
  arguments are needed (`BUILD_ID`/`BUILD_DATE` only label the version shown in the app). The web image is generic:
  the API upstream is the runtime variable `API_URL` (default `http://teamguess-api:8080`).
- GitLab: `.gitlab-ci.yml` does the same with Buildah into the project's registry (and optionally GHCR); create a
  weekly pipeline schedule under CI/CD → Schedules.

---

## Docker Compose

Files: [`deploy/compose/`](../deploy/compose) – `docker-compose.yml` (Postgres, Redis, API, web, Caddy),
`Caddyfile`, `postgres-init.sh` (creates the app role on first start), `.env.example`.

### Install

Requirements: a Linux host with Docker Engine + Compose v2, a DNS record for your host name pointing to it, ports
80 and 443 reachable (Let's Encrypt).

```bash
git clone https://github.com/fashberg/TeamGuess.git && cd TeamGuess/deploy/compose
cp .env.example .env
# edit .env: TEAMGUESS_HOST, ACME_EMAIL and the secrets:
#   POSTGRES_PASSWORD / APP_DB_PASSWORD: openssl rand -hex 24
#   ENCRYPTION_KEY: openssl rand -base64 32
docker compose up -d
docker compose ps          # api/web/postgres/redis become "healthy"
docker compose exec api /server create-admin you@example.com "My Company"
```

(Only the four files of `deploy/compose/` are needed on the server; cloning the repository is just the easiest way to
get them.)

**Keep `.env` safe and backed up.** `ENCRYPTION_KEY` encrypts API keys, SSO and SMTP secrets inside the database –
without it they cannot be decrypted. The DB passwords are only applied when the database is created; changing them
later in `.env` requires changing the roles in Postgres too (`ALTER ROLE … PASSWORD …`).

Optional settings (`.env`): `TENANT`, `DEMO_TENANTS`, `SUPER_ADMIN_EMAILS`, `IMPRINT`/`IMPRINT_EMAIL`, SMTP,
Entra ID – see the comments in `.env.example`. Further API variables can be added to the `api` service's
`environment` (e.g. `TENANT_IMPORT_MAX_MB`).

### Subdomain mode with Compose

1. DNS: `A`/`AAAA` records for `teamguess.example.com` **and** `*.teamguess.example.com`.
2. `.env`: `BASE_DOMAIN=teamguess.example.com` (and `TEAMGUESS_HOST=teamguess.example.com`).
3. Wildcard certificate via DNS-01: Caddy needs your DNS provider's module. Build a Caddy image with it, e.g.

   ```dockerfile
   # deploy/compose/caddy.Dockerfile
   FROM caddy:2-builder AS build
   RUN xcaddy build --with github.com/caddy-dns/cloudflare
   FROM caddy:2-alpine
   COPY --from=build /usr/bin/caddy /usr/bin/caddy
   ```

   then in `docker-compose.yml` replace `image: caddy:2-alpine` with `build: { context: ., dockerfile: caddy.Dockerfile }`,
   pass the provider token (e.g. `CLOUDFLARE_API_TOKEN`) to the `caddy` service and switch the site block in the
   `Caddyfile` to the commented subdomain block (`{$BASE_DOMAIN}, *.{$BASE_DOMAIN}` with `tls { dns … }`).
   Other providers: <https://caddyserver.com/docs/modules/> (search for `dns.providers`).

Single-host mode works out of the box without any of this.

### Updates

```bash
docker compose pull && docker compose up -d     # migrations run on API start
docker image prune -f
```

With `TEAMGUESS_TAG=latest` this also picks up the weekly security rebuilds; run it from cron (e.g. weekly) for
automatic updates, or use a container updater such as Watchtower. With a pinned `TEAMGUESS_TAG=1.2.3`, change the
tag to upgrade.

Running behind an existing reverse proxy instead of Caddy: remove the `caddy` service, publish `web` (1337) and
`api` (8080) on localhost and replicate the routing of the `Caddyfile` (`/api/*`, `/ws`, `/.well-known/oauth-*` →
API, rest → web, WebSocket upgrade, no response buffering, `X-Forwarded-Host`/`-Proto` set, no body limit for
`/api/admin/tenants`).

### Backup and restore (Compose)

```bash
# Database (custom format) and media volume
docker compose exec -T postgres pg_dump -U teamguess -Fc teamguess > teamguess-$(date +%F).dump
docker run --rm -v teamguess_media:/media:ro -v "$PWD":/backup alpine tar czf /backup/media-$(date +%F).tgz -C /media .
# plus the .env file (ENCRYPTION_KEY!)
```

Restore into a fresh installation (same `.env`):

```bash
docker compose up -d postgres redis && docker compose stop api web
docker compose exec -T postgres pg_restore -U teamguess -d teamguess --clean --if-exists < teamguess-2026-01-01.dump
docker run --rm -v teamguess_media:/media -v "$PWD":/backup alpine sh -c 'tar xzf /backup/media-2026-01-01.tgz -C /media && chown -R 65532:65532 /media'
docker compose up -d
```

The volume names carry the compose project name (`teamguess_…` by default, see `docker volume ls`). Single tenants
can also be exported/imported as ZIP in the platform console (HOWTO "Managing tenants").

---

## Helm

Chart: [`deploy/helm/teamguess`](../deploy/helm/teamguess) – API, web, Ingress (single-host or subdomain mode),
cert-manager integration, bundled Postgres StatefulSet + Redis (or external services), generated secrets that
survive upgrades.

```bash
helm repo add teamguess https://fashberg.github.io/TeamGuess
helm repo update
helm install teamguess teamguess/teamguess -n teamguess --create-namespace -f my-values.yaml
# or from GHCR (OCI):
helm install teamguess oci://ghcr.io/fashberg/charts/teamguess --version 1.2.3 -n teamguess --create-namespace -f my-values.yaml
```

The chart version equals the app version (git tag `v1.2.3` → chart `1.2.3`, default image tag `1.2.3`). Set
`api.image.tag`/`web.image.tag` to `latest` to follow `main` (pull policy then defaults to `Always`).
All values are documented in [`values.yaml`](../deploy/helm/teamguess/values.yaml) and checked by
`values.schema.json`.

### Single-host mode

```yaml
# my-values.yaml
ingress:
  className: traefik            # k3s default; nginx for ingress-nginx
  host: teamguess.example.com
  certManager:
    issuerName: letsencrypt-prod
    issuerKind: ClusterIssuer   # or Issuer; createIssuer: true creates a namespace Issuer (HTTP-01)
config:
  tenant: acme                  # optional: /login goes straight to this tenant
  superAdminEmails: you@example.com
  smtp:
    host: smtp.example.com
    user: teamguess
    password: "…"               # or smtp.existingSecret (key SMTP_PASSWORD)
    from: "TeamGuess <noreply@example.com>"
```

cert-manager itself is not part of the chart (`helm install cert-manager jetstack/cert-manager --set crds.enabled=true`).
Without cert-manager set `ingress.certManager.enabled: false` and provide the TLS secret `ingress.tls.secretName`.

### Subdomain mode

```yaml
config:
  baseDomain: teamguess.example.com
  demoTenants: "demo:company,familydemo:family"     # optional
  imprint: "Jane Doe|Main Street 1|12345 City"
  imprintEmail: legal@example.com
ingress:
  className: traefik
  wildcardCertificate:
    issuerName: letsencrypt-dns01    # an Issuer with a DNS-01 solver for your zone (create it yourself)
```

The chart creates the Certificate `<release>-wildcard` for `<base>` + `*.<base>` (secret `<release>-wildcard-tls`)
and one Ingress with the hosts `<base>`, `www.<base>` and `*.<base>`. A DNS-01 issuer example (Cloudflare):

```yaml
apiVersion: cert-manager.io/v1
kind: Issuer
metadata: { name: letsencrypt-dns01, namespace: teamguess }
spec:
  acme:
    server: https://acme-v02.api.letsencrypt.org/directory
    email: admin@example.com
    privateKeySecretRef: { name: letsencrypt-dns01 }
    solvers:
      - dns01:
          cloudflare:
            apiTokenSecretRef: { name: cloudflare-api-token, key: api-token }
```

Entra SSO in subdomain mode: every tenant signs in on its own host – register
`https://<slug>.<base>/api/auth/entra/callback` per tenant (the SSO wizard shows the exact value).

### Secrets

Without `secrets.existingSecret` the chart creates `<release>-secrets` on the first install with random
`DB_PASSWORD`, `APP_DB_PASSWORD` and `ENCRYPTION_KEY` (or the values from `secrets.*`). On every upgrade the live
values are read back (`lookup`) – **they never rotate** – and the secret is kept on `helm uninstall`
(`helm.sh/resource-policy: keep`, same for the media PVC). Back it up:

```bash
kubectl -n teamguess get secret teamguess-secrets -o yaml > teamguess-secrets.backup.yaml
```

Your own secret instead: `secrets.existingSecret: my-secret` with the keys `ENCRYPTION_KEY` and – with the bundled
Postgres – `DB_PASSWORD`, `APP_DB_PASSWORD` (URL-safe; they are embedded into the connection URLs). Tools that
render without cluster access (`helm template`, Argo CD, Flux with `--dry-run`) cannot `lookup`: use
`existingSecret` there, otherwise every render produces new random values.

SMTP and Entra secrets: `config.smtp.password` / `config.entra.clientSecret` (stored in the chart secret) or
`config.smtp.existingSecret` / `config.entra.existingSecret` (keys `SMTP_PASSWORD` / `ENTRA_CLIENT_SECRET`).

### External Postgres / Redis

```yaml
postgresql: { enabled: false }
externalDatabase:
  existingSecret: teamguess-db     # keys DATABASE_URL (owner role) and DATABASE_APP_URL (app role)
redis: { enabled: false }
externalRedis:
  url: redis://redis.example.internal:6379/0     # or existingSecret with key REDIS_URL
```

The app role must not own the tables, so row-level security applies to it:

```sql
CREATE ROLE teamguess_app LOGIN PASSWORD '…';
GRANT CONNECT ON DATABASE teamguess TO teamguess_app;
```

The migrations (run by the owner role on API start) grant the table privileges to `teamguess_app`.

### Other settings

- `config.env` – further plain API variables (`TENANT_IMPORT_MAX_MB`, `SIGNUP_NOTIFY_EMAIL`, `LOG_PERSIST`, …);
  `api.extraEnv`/`api.extraEnvFrom`/`web.extraEnv` for arbitrary env entries.
- Private registry: `imagePullSecrets: [{name: …}]` or `registryCredentials` (the chart creates the pull secret).
- Zero-downtime rollouts are the default (`RollingUpdate` with `maxSurge: 1`, `maxUnavailable: 0`, readiness
  `/readyz`, web `preStop` sleep, `terminationGracePeriodSeconds: 30`). The media volume is `ReadWriteOnce`: fine
  for one API replica on single-node clusters (both pods share the node during a rollout); multi-node clusters with
  network storage need `api.persistence.accessModes: [ReadWriteMany]` or the API pinned to one node.
- `ingress.tenantTransfer.enabled` adds a second Ingress for `/api/admin/tenants` with ingress-nginx annotations
  for unbuffered uploads up to 1.1 GB (tenant restore).

### Upgrades

```bash
helm repo update
helm upgrade teamguess teamguess/teamguess -n teamguess -f my-values.yaml          # newest release
helm upgrade teamguess teamguess/teamguess -n teamguess -f my-values.yaml --version 1.2.3
kubectl -n teamguess rollout restart deploy/teamguess-api deploy/teamguess-web      # pull a moving tag (latest) again
```

Migrations run on API start and are backward compatible (the old pod keeps serving during the rollout). A changed
API ConfigMap restarts the API automatically (checksum annotation).

### Backup and restore (Helm)

```bash
NS=teamguess
kubectl -n $NS exec teamguess-postgres-0 -- pg_dump -U teamguess -Fc teamguess > teamguess-$(date +%F).dump
```

Media: the API image is distroless (no `tar`), so mount the PVC in a helper pod on the same node:

```bash
NODE=$(kubectl -n $NS get pod -l app.kubernetes.io/component=api -o jsonpath='{.items[0].spec.nodeName}')
kubectl -n $NS run media-backup --rm -i -q --restart=Never --image=alpine --overrides='{
  "spec": {"nodeName": "'$NODE'", "containers": [{"name": "b", "image": "alpine", "stdin": true,
    "command": ["tar", "czf", "-", "-C", "/media", "."],
    "volumeMounts": [{"name": "m", "mountPath": "/media", "readOnly": true}]}],
  "volumes": [{"name": "m", "persistentVolumeClaim": {"claimName": "teamguess-media"}}]}}' > media-$(date +%F).tgz
```

(With `legacyManifests: true` the Postgres pod is `postgres-0`.)

Restore: install the chart with the **same secret** (apply the backed-up secret first or use `existingSecret`),
scale the API to 0, `pg_restore` and unpack the media archive:

```bash
kubectl -n $NS scale deploy/teamguess-api --replicas=0
kubectl -n $NS exec -i teamguess-postgres-0 -- pg_restore -U teamguess -d teamguess --clean --if-exists < teamguess-2026-01-01.dump
# media: same helper pod with "command": ["tar", "xzf", "-", "-C", "/media"] (no readOnly) and < media-….tgz
kubectl -n $NS scale deploy/teamguess-api --replicas=1
```

### Migrating from deploy/k8s

An installation created by `deploy/k8s/02-setup.sh`/`04-deploy.sh` can be taken over by Helm **in place** –
same Postgres volume, media volume and secrets, no dump/restore. The preset `legacyManifests: true` +
`fullnameOverride: teamguess` renders exactly the old resource names and the old (immutable) selectors
`app: <name>`: StatefulSet/Service `postgres` (PVC `data-postgres-0`), Deployment/Service `redis` + PVC
`redis-data`, ConfigMap `postgres-init`, Deployments/Services `teamguess-api`/`teamguess-web`, PVC
`teamguess-media`, ConfigMap `teamguess-api-config`, Secret `teamguess-secrets`, Ingresses `teamguess` +
`teamguess-tenant-transfer`, Issuer `letsencrypt-prod`, Certificate `teamguess-wildcard` (subdomain mode).

1. **Back up first** (Postgres dump, media, `teamguess-secrets` – see above).
2. **Values** – take every setting from the target file (`.secrets/targets/<target>.env`) and the
   `teamguess-api-env` secret:

   ```yaml
   fullnameOverride: teamguess
   legacyManifests: true
   api:
     image: { repository: registry.example.com/teamguess/teamguess-api, tag: latest }   # or the GHCR images
     persistence: { size: 10Gi, storageClass: local-path }     # = MEDIA_SIZE and the live storage class
   web:
     image: { repository: registry.example.com/teamguess/teamguess-web, tag: latest }
   postgresql:
     persistence: { size: 10Gi, storageClass: local-path }     # = DB_SIZE – must match exactly (immutable)
   redis:
     persistence: { size: 1Gi, storageClass: local-path }
   imagePullSecrets: [{ name: teamguess-registry }]            # keep the existing pull secret (unmanaged)
   ingress:
     className: traefik                                        # INGRESS_CLASS
     host: teamguess.example.com                               # HOST
     certManager: { issuerName: letsencrypt-prod, issuerKind: Issuer, createIssuer: true, acmeEmail: admin@example.com }
     # subdomain targets: wildcardCertificate: { issuerName: <WILDCARD_ISSUER> }
   config:
     baseDomain: ""            # BASE_DOMAIN
     tenant: ""                # TENANT
     demoTenants: ""           # DEMO_TENANTS
     imprint: ""               # IMPRINT
     imprintEmail: ""          # IMPRINT_EMAIL
     superAdminEmails: ""      # from teamguess-api-env
     entra: { clientId: "", clientSecret: "" }   # from teamguess-api-env (if used)
   ```

   Storage classes and sizes of the live objects:
   `kubectl -n teamguess get pvc -o custom-columns=NAME:.metadata.name,CLASS:.spec.storageClassName,SIZE:.spec.resources.requests.storage`.
   Use `createIssuer: true` only if the namespace Issuer from `05-issuer.yaml` exists (it is then adopted);
   with the ClusterIssuer use `issuerKind: ClusterIssuer` and `createIssuer: false`.
3. **Mark the existing objects as owned by the release** (Helm refuses to touch unowned objects):

   ```bash
   NS=teamguess REL=teamguess
   for r in statefulset/postgres service/postgres configmap/postgres-init \
            deployment/redis service/redis pvc/redis-data \
            configmap/teamguess-api-config service/teamguess-api pvc/teamguess-media deployment/teamguess-api \
            service/teamguess-web deployment/teamguess-web secret/teamguess-secrets \
            ingress/teamguess ingress/teamguess-tenant-transfer \
            issuer/letsencrypt-prod certificate/teamguess-wildcard; do   # skip the last two if not present/used
     kubectl -n $NS annotate "$r" meta.helm.sh/release-name=$REL meta.helm.sh/release-namespace=$NS --overwrite
     kubectl -n $NS label "$r" app.kubernetes.io/managed-by=Helm --overwrite
   done
   ```

4. **Check, then install:**

   ```bash
   helm template teamguess teamguess/teamguess -n teamguess -f legacy-values.yaml | kubectl -n teamguess diff -f - | less
   helm install teamguess teamguess/teamguess -n teamguess -f legacy-values.yaml
   ```

   The diff should show only labels, named ports, env wiring and annotations – no changes to selectors, the
   StatefulSet's `volumeClaimTemplates` or PVC specs (if it does, fix sizes/storage classes; Kubernetes rejects
   those changes anyway). The Secret shows new random data in the diff because `helm template` cannot read the
   live secret – `helm install` reads it (`lookup`) and keeps the existing values. API and web roll over without
   downtime; Postgres and Redis restart once (a few seconds).

   If the install is rejected with `StatefulSet.apps "postgres" is invalid: spec: Forbidden: updates to statefulset
   spec …` (some Kubernetes versions compare server-side defaults of the claim template), delete only the
   StatefulSet object and keep its pod and volume, then run `helm install` again – the new StatefulSet adopts the
   running pod and the PVC `data-postgres-0`:

   ```bash
   kubectl -n teamguess delete statefulset postgres --cascade=orphan
   ```
5. **Clean up:** the API no longer reads `teamguess-api-env` – delete it once everything runs
   (`kubectl -n teamguess delete secret teamguess-api-env`). From now on use `helm upgrade` instead of the
   `deploy/k8s` scripts; never apply the old manifests to this namespace again.

Do not switch `legacyManifests` off on a running release – the selectors would change (immutable). A fresh
install with the standard names plus a dump/restore is the alternative.

---

## CI/CD (maintainers)

- `.github/workflows/ci.yml` – `go vet` + `go test` (Postgres/Redis services), `tsc --noEmit`, `helm lint`,
  `helm template` + kubeconform for single-host, subdomain, external and legacy values.
- `.github/workflows/images.yml` – images (see [above](#images-and-automatic-rebuilds)).
- `.github/workflows/helm.yml` – on `v*` tags: chart `X.Y.Z` (= tag) to the GitHub Pages Helm repository (branch
  `gh-pages`, created on the first run) and to `oci://ghcr.io/fashberg/charts`.
- `.github/dependabot.yml` – weekly grouped updates for Go modules, npm (pnpm lockfile), Dockerfiles and actions.
- One-time repository setup: GitHub Pages from branch `gh-pages` (root); after the first image/chart push set the
  GHCR packages `teamguess-api`, `teamguess-web` and `charts/teamguess` to public.
