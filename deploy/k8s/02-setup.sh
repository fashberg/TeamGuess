#!/usr/bin/env bash
# Step 2 – initial setup on the k3s node (as cluster-admin, e.g. root with /etc/rancher/k3s/k3s.yaml):
#   cert-manager + Let's Encrypt (ACME_EMAIL), secrets, Postgres, Redis, backend (photos on a local volume), web, ingress.
# Idempotent: can be re-run for updates (secrets are preserved).
#   Target: detected from the hostname (.secrets/targets/*.env, NODE=…) or TARGET=<target>
set -euo pipefail
cd "$(dirname "$0")"
# shellcheck disable=SC1091
. ../targets/detect.sh
# shellcheck disable=SC1091
. ../targets/load.sh
[ -n "$ACME_EMAIL" ] || { echo "ACME_EMAIL missing (.secrets/targets/$TARGET.env)" >&2; exit 1; }
DB_SIZE=${DB_SIZE:-10Gi}
MEDIA_SIZE=${MEDIA_SIZE:-10Gi}
TAG=${TAG:-latest}
# Harbor (cluster pulls without a pull secret). REGISTRY="" → images imported directly into k3s by 03-images.sh
CERT_MANAGER_VERSION=${CERT_MANAGER_VERSION:-v1.16.2}

export KUBECONFIG=${KUBECONFIG:-/etc/rancher/k3s/k3s.yaml}
command -v envsubst >/dev/null || { echo "envsubst missing: apt-get install -y gettext-base" >&2; exit 1; }

if [ -n "$REGISTRY" ]; then
  API_IMAGE="$REGISTRY/teamguess-api:$TAG"; WEB_IMAGE="$REGISTRY/teamguess-web:$TAG"
else
  API_IMAGE="docker.io/library/teamguess-api:$TAG"; WEB_IMAGE="docker.io/library/teamguess-web:$TAG"
fi

echo "==> Namespace $NS"
kubectl get ns "$NS" >/dev/null 2>&1 || kubectl create namespace "$NS"

echo "==> Checking IngressClass ($INGRESS_CLASS)"
kubectl get ingressclass "$INGRESS_CLASS" >/dev/null 2>&1 || {
  echo "IngressClass '$INGRESS_CLASS' not found. Available:"; kubectl get ingressclass; exit 1; }

echo "==> StorageClass"
STORAGE_CLASS=${STORAGE_CLASS:-$(kubectl get storageclass -o jsonpath='{.items[?(@.metadata.annotations.storageclass\.kubernetes\.io/is-default-class=="true")].metadata.name}')}
[ -n "$STORAGE_CLASS" ] || { echo "No default StorageClass (k3s: local-path expected)" >&2; exit 1; }
STORAGE_CLASS_LINE="storageClassName: $STORAGE_CLASS"
echo "    $STORAGE_CLASS"

echo "==> cert-manager"
if ! kubectl get crd certificates.cert-manager.io >/dev/null 2>&1; then
  kubectl apply -f "https://github.com/cert-manager/cert-manager/releases/download/$CERT_MANAGER_VERSION/cert-manager.yaml"
  kubectl -n cert-manager rollout status deploy/cert-manager-webhook --timeout=180s
else
  echo "    already installed"
fi

echo "==> Secrets (created on first run only)"
rand() { openssl rand -base64 "$1" | tr -d '\n=+/' | cut -c1-"$2"; }
if ! kubectl -n "$NS" get secret teamguess-secrets >/dev/null 2>&1; then
  DB_PASSWORD=$(rand 32 32); APP_DB_PASSWORD=$(rand 32 32)
  ENCRYPTION_KEY=$(openssl rand -base64 32)
  kubectl -n "$NS" create secret generic teamguess-secrets \
    --from-literal=DB_PASSWORD="$DB_PASSWORD" --from-literal=APP_DB_PASSWORD="$APP_DB_PASSWORD" \
    --from-literal=ENCRYPTION_KEY="$ENCRYPTION_KEY"
  echo "    created – keep ENCRYPTION_KEY safe (it encrypts secrets/API keys in the DB)!"
fi
get() { kubectl -n "$NS" get secret teamguess-secrets -o jsonpath="{.data.$1}" | base64 -d; }
DB_PASSWORD=$(get DB_PASSWORD); APP_DB_PASSWORD=$(get APP_DB_PASSWORD); ENCRYPTION_KEY=$(get ENCRYPTION_KEY)

# Derived secrets (updated on every run)
kubectl -n "$NS" create secret generic teamguess-api-env \
  --from-literal=DATABASE_URL="postgres://teamguess:$DB_PASSWORD@postgres:5432/teamguess?sslmode=disable" \
  --from-literal=DATABASE_APP_URL="postgres://teamguess_app:$APP_DB_PASSWORD@postgres:5432/teamguess?sslmode=disable" \
  --from-literal=ENCRYPTION_KEY="$ENCRYPTION_KEY" \
  --from-literal=ENTRA_CLIENT_ID="${ENTRA_CLIENT_ID:-}" --from-literal=ENTRA_CLIENT_SECRET="${ENTRA_CLIENT_SECRET:-}" \
  --from-literal=SUPER_ADMIN_EMAILS="${SUPER_ADMIN_EMAILS:-}" \
  --dry-run=client -o yaml | kubectl apply -f -

# Pull secret for the private Harbor project: from REGISTRY_USER/-PASSWORD or ../../.secrets/harbor.env.
# Attached to the default ServiceAccount → applies to all pods in the namespace.
IMAGE_PULL_SECRETS=""
if [ -z "${REGISTRY_USER:-}" ] && [ -f "$SECRETS_DIR/$HARBOR_ENV" ]; then
  # shellcheck disable=SC1090
  . "$SECRETS_DIR/$HARBOR_ENV"; REGISTRY_USER=$HARBOR_USER; REGISTRY_PASSWORD=$HARBOR_PASSWORD
fi
if [ -n "$REGISTRY" ] && [ -n "${REGISTRY_USER:-}" ]; then
  kubectl -n "$NS" create secret docker-registry teamguess-registry --docker-server="${REGISTRY%%/*}" \
    --docker-username="$REGISTRY_USER" --docker-password="$REGISTRY_PASSWORD" --dry-run=client -o yaml | kubectl apply -f -
  kubectl -n "$NS" patch serviceaccount default -p '{"imagePullSecrets":[{"name":"teamguess-registry"}]}'
elif [ -n "$REGISTRY" ]; then
  echo "    Note: no pull secret (REGISTRY_USER or .secrets/$HARBOR_ENV) – pulls from a private Harbor project will fail (401)."
fi

echo "==> Applying manifests"
BASE_DOMAIN=${BASE_DOMAIN:-}; WILDCARD_ISSUER=${WILDCARD_ISSUER:-}; TENANT=${TENANT:-}; DEMO_TENANTS=${DEMO_TENANTS:-}; IMPRINT=${IMPRINT:-}; IMPRINT_EMAIL=${IMPRINT_EMAIL:-}
[ -z "$BASE_DOMAIN" ] || [ -n "$WILDCARD_ISSUER" ] || { echo "BASE_DOMAIN set but WILDCARD_ISSUER missing" >&2; exit 1; }
export NS HOST ACME_EMAIL CERT_ISSUER INGRESS_CLASS DB_SIZE MEDIA_SIZE API_IMAGE WEB_IMAGE STORAGE_CLASS_LINE IMAGE_PULL_SECRETS BASE_DOMAIN WILDCARD_ISSUER TENANT DEMO_TENANTS IMPRINT IMPRINT_EMAIL
VARS='${NS} ${HOST} ${ACME_EMAIL} ${CERT_ISSUER} ${INGRESS_CLASS} ${DB_SIZE} ${MEDIA_SIZE} ${API_IMAGE} ${WEB_IMAGE} ${STORAGE_CLASS_LINE} ${IMAGE_PULL_SECRETS} ${BASE_DOMAIN} ${WILDCARD_ISSUER} ${TENANT} ${DEMO_TENANTS} ${IMPRINT} ${IMPRINT_EMAIL}'
# Subdomain mode (BASE_DOMAIN set): wildcard Certificate + subdomain ingress instead of the single-host ingress.
skip_manifest() {
  case "$1" in
    *06-certificate.yaml|*60-ingress-subdomains.yaml) [ -z "${BASE_DOMAIN:-}" ];;
    *60-ingress.yaml) [ -n "${BASE_DOMAIN:-}" ];;
    *) return 1;;
  esac
}
for f in manifests/*.yaml; do
  skip_manifest "$f" && continue
  envsubst "$VARS" < "$f" | kubectl apply -f -
done
# Do not pull locally imported images from a registry
if [ -z "$REGISTRY" ]; then
  for d in teamguess-api teamguess-web; do
    kubectl -n "$NS" patch deploy "$d" --type=json -p='[{"op":"replace","path":"/spec/template/spec/containers/0/imagePullPolicy","value":"IfNotPresent"}]'
  done
fi
kubectl -n "$NS" rollout restart deploy/teamguess-api deploy/teamguess-web >/dev/null

echo "==> Waiting for rollout"
kubectl -n "$NS" rollout status statefulset/postgres --timeout=300s
for d in redis teamguess-api teamguess-web; do kubectl -n "$NS" rollout status deploy/$d --timeout=300s; done

echo "==> Certificate (Let's Encrypt, may take 1–2 minutes)"
CERT=teamguess-tls; [ -z "$BASE_DOMAIN" ] || CERT=teamguess-wildcard
kubectl -n "$NS" wait --for=condition=Ready "certificate/$CERT" --timeout=300s || \
  echo "    not ready yet – check with: kubectl -n $NS describe certificate $CERT (DNS $HOST → node IP? port 80 open? DNS-01 issuer?)"

cat <<TXT

Done: https://$HOST

First platform admin (password is printed, TOTP set up on first login):
  kubectl -n $NS exec deploy/teamguess-api -- /server create-admin <email> "<tenant>"
Then: https://$HOST/login/local → Admin login → Admin → SSO & Import
(subdomain mode: https://admin.$BASE_DOMAIN).
TXT
