#!/usr/bin/env bash
# Set up/update an installation remotely (only namespace rights needed, via bin/ktg):
#   TARGET=<target> ./deploy/k8s/04-deploy.sh
# Secrets are created on the first run (and kept afterwards), pull secret from .secrets/<HARBOR_ENV>,
# then all manifests except the ClusterIssuer (00, needs cluster-admin → 02-setup.sh on the node).
# Push images first: TARGETS=$TARGET ./deploy/k8s/03-images.sh
set -euo pipefail
cd "$(dirname "$0")/../.."
# shellcheck disable=SC1091
. deploy/targets/load.sh
K="bin/ktg -n $NS"
[ -n "$ACME_EMAIL" ] || { echo "ACME_EMAIL missing (.secrets/targets/$TARGET.env)" >&2; exit 1; }
command -v envsubst >/dev/null || { echo "envsubst missing: apt-get install -y gettext-base" >&2; exit 1; }
TAG=${TAG:-latest}
DB_SIZE=${DB_SIZE:-10Gi}; MEDIA_SIZE=${MEDIA_SIZE:-10Gi}
API_IMAGE="$REGISTRY/teamguess-api:$TAG"; WEB_IMAGE="$REGISTRY/teamguess-web:$TAG"
echo "==> Target $TARGET: https://$HOST (namespace $NS)"

$K get ingressclass "$INGRESS_CLASS" >/dev/null || { echo "IngressClass '$INGRESS_CLASS' missing. Available:"; $K get ingressclass; exit 1; }
STORAGE_CLASS=${STORAGE_CLASS:-$($K get storageclass -o jsonpath='{.items[?(@.metadata.annotations.storageclass\.kubernetes\.io/is-default-class=="true")].metadata.name}')}
[ -n "$STORAGE_CLASS" ] || { echo "No default StorageClass – set STORAGE_CLASS" >&2; exit 1; }
STORAGE_CLASS_LINE="storageClassName: $STORAGE_CLASS"

echo "==> Secrets"
rand() { openssl rand -base64 "$1" | tr -d '\n=+/' | cut -c1-"$2"; }
if ! $K get secret teamguess-secrets >/dev/null 2>&1; then
  $K create secret generic teamguess-secrets --from-literal=DB_PASSWORD="$(rand 32 32)" \
    --from-literal=APP_DB_PASSWORD="$(rand 32 32)" --from-literal=ENCRYPTION_KEY="$(openssl rand -base64 32)"
  echo "    created – keep ENCRYPTION_KEY safe: bin/ktg get secret teamguess-secrets -o jsonpath='{.data.ENCRYPTION_KEY}' | base64 -d"
fi
get() { $K get secret teamguess-secrets -o jsonpath="{.data.$1}" | base64 -d; }
DB_PASSWORD=$(get DB_PASSWORD); APP_DB_PASSWORD=$(get APP_DB_PASSWORD); ENCRYPTION_KEY=$(get ENCRYPTION_KEY)
$K create secret generic teamguess-api-env \
  --from-literal=DATABASE_URL="postgres://teamguess:$DB_PASSWORD@postgres:5432/teamguess?sslmode=disable" \
  --from-literal=DATABASE_APP_URL="postgres://teamguess_app:$APP_DB_PASSWORD@postgres:5432/teamguess?sslmode=disable" \
  --from-literal=ENCRYPTION_KEY="$ENCRYPTION_KEY" \
  --from-literal=ENTRA_CLIENT_ID="${ENTRA_CLIENT_ID:-}" --from-literal=ENTRA_CLIENT_SECRET="${ENTRA_CLIENT_SECRET:-}" \
  --from-literal=SUPER_ADMIN_EMAILS="${SUPER_ADMIN_EMAILS:-}" --dry-run=client -o yaml | $K apply -f -

echo "==> Pull-Secret ($REGISTRY)"
# shellcheck disable=SC1090
. "$SECRETS_DIR/$HARBOR_ENV"
$K create secret docker-registry teamguess-registry --docker-server="${REGISTRY%%/*}" \
  --docker-username="$HARBOR_USER" --docker-password="$HARBOR_PASSWORD" --dry-run=client -o yaml | $K apply -f -
$K patch serviceaccount default -p '{"imagePullSecrets":[{"name":"teamguess-registry"}]}' >/dev/null

echo "==> Manifests"
IMAGE_PULL_SECRETS=""
BASE_DOMAIN=${BASE_DOMAIN:-}; WILDCARD_ISSUER=${WILDCARD_ISSUER:-}; TENANT=${TENANT:-}; DEMO_TENANTS=${DEMO_TENANTS:-}; IMPRINT=${IMPRINT:-}; IMPRINT_EMAIL=${IMPRINT_EMAIL:-}
[ -z "$BASE_DOMAIN" ] || [ -n "$WILDCARD_ISSUER" ] || { echo "BASE_DOMAIN set but WILDCARD_ISSUER missing" >&2; exit 1; }
[ -z "$BASE_DOMAIN" ] || $K get issuer "$WILDCARD_ISSUER" >/dev/null || \
  { echo "Issuer '$WILDCARD_ISSUER' missing – create it first (HOWTO \"Subdomain mode\")" >&2; exit 1; }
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
for f in deploy/k8s/manifests/*.yaml; do
  case "$f" in *00-cluster-issuer.yaml) continue;; esac
  skip_manifest "$f" && continue
  envsubst "$VARS" < "$f" | $K apply -f -
done

echo "==> Rollout"
$K rollout status statefulset/postgres --timeout=300s
for d in redis teamguess-api teamguess-web; do $K rollout status deploy/$d --timeout=300s; done
echo "==> Certificate"
CERT=teamguess-tls; [ -z "$BASE_DOMAIN" ] || CERT=teamguess-wildcard
$K wait --for=condition=Ready "certificate/$CERT" --timeout=300s || \
  echo "    not ready yet – bin/ktg describe certificate $CERT (DNS $HOST → node? port 80 open? DNS-01 issuer?)"
echo "Done: https://$HOST"
