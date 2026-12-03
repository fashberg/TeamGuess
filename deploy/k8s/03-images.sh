#!/usr/bin/env bash
# Build images and push them to Harbor (default) – the k3s cluster pulls from there without a token.
#   Targets: TARGETS="a b" (default: $TARGET or the only target) – registry/credentials per target from .secrets/targets/*.env
#   and .secrets/<HARBOR_ENV> (HARBOR_USER=…, HARBOR_PASSWORD=…; do not commit)
#   TAG=v1.2.3 ./03-images.sh          (default: git commit + latest)
#   REGISTRY="" ./03-images.sh         → import into k3s via ssh without a registry (fallback)
set -euo pipefail
cd "$(dirname "$0")/../.."
TAG=${TAG:-$(git rev-parse --short HEAD)}
TARGETS=${TARGETS:-${TARGET:-}}
if [ -z "$TARGETS" ]; then TARGETS=$(. deploy/targets/load.sh && echo "$TARGET") || exit 1; fi
SSH_USER=${SSH_USER:-root}

python3 scripts/gen-sbom.py || echo "WARN: SBOM not updated"
docker build -t "teamguess-api:$TAG" backend
# API_URL is a runtime setting of the web container (manifests/50-web.yaml), not a build argument
docker build -t "teamguess-web:$TAG" --build-arg BUILD_ID="$TAG" --build-arg BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)" web

for target in $TARGETS; do
  # Load target values in a subshell (each target has its own registry/credentials)
  (
  # shellcheck disable=SC1091
  TARGET=$target . deploy/targets/load.sh
  if [ -n "$REGISTRY" ]; then
    if [ -f "$SECRETS_DIR/$HARBOR_ENV" ]; then
      # shellcheck disable=SC1090
      . "$SECRETS_DIR/$HARBOR_ENV"
      echo "$HARBOR_PASSWORD" | docker login "${REGISTRY%%/*}" -u "$HARBOR_USER" --password-stdin
    fi
    for i in api web; do
      for t in "$TAG" latest; do
        docker tag "teamguess-$i:$TAG" "$REGISTRY/teamguess-$i:$t"
        docker push "$REGISTRY/teamguess-$i:$t"
      done
    done
    echo "[$target] Pushed: $REGISTRY/teamguess-{api,web}:{$TAG,latest}"
  else
    for i in api web; do
      echo "==> teamguess-$i → $NODE"
      docker save "teamguess-$i:$TAG" | ssh "$SSH_USER@$NODE" "k3s ctr images import -"
    done
  fi
  )
done
# Save local disk space: remove older TeamGuess images (Harbor keeps all versions)
docker images --format '{{.Repository}}:{{.Tag}}' | grep -E '(^|/)teamguess-(api|web):' | grep -vE ":($TAG|latest)$" | xargs -r docker rmi -f >/dev/null || true
docker image prune -f >/dev/null || true
echo "Deploy: TARGET=<target> bin/ktg rollout restart deploy/teamguess-api deploy/teamguess-web"
