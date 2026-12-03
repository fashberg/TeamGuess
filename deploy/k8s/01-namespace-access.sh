#!/usr/bin/env bash
# Step 1 – run on the cluster node (as cluster-admin):
#   namespace "teamguess", a ServiceAccount with admin rights ONLY in this namespace,
#   a long-lived token + kubeconfig for remote administration, and a firewall rule for the admin IPs.
#   Target: detected from the hostname (.secrets/targets/*.env, NODE=…) or TARGET=<target>
set -euo pipefail
# shellcheck disable=SC1091
. "$(dirname "$0")/../targets/detect.sh"
# shellcheck disable=SC1091
. "$(dirname "$0")/../targets/load.sh"
# Guard: explicit target does not match this node → avoid writing a kubeconfig with the wrong server address
THIS_HOST=$(hostname -f 2>/dev/null || hostname)
if [ "${THIS_HOST%%.*}" != "${NODE%%.*}" ] && [ -z "${FORCE:-}" ]; then
  echo "This node ($THIS_HOST) does not match target '$TARGET' (node $NODE). Intentional? Set FORCE=1." >&2
  exit 1
fi
SA=teamguess-admin
OUT=${OUT:-$SECRETS_DIR/$KUBECONFIG_FILE}
mkdir -p "$SECRETS_DIR" && chmod 700 "$SECRETS_DIR"

kubectl get ns "$NS" >/dev/null 2>&1 || kubectl create namespace "$NS"
kubectl label ns "$NS" app.kubernetes.io/part-of=teamguess --overwrite

# ServiceAccount + admin rights in the namespace only (ClusterRole "admin" via RoleBinding)
kubectl -n "$NS" get sa "$SA" >/dev/null 2>&1 || kubectl -n "$NS" create serviceaccount "$SA"
kubectl -n "$NS" create rolebinding "$SA" --clusterrole=admin --serviceaccount="$NS:$SA" \
  --dry-run=client -o yaml | kubectl apply -f -
# Read access to IngressClasses/StorageClasses/ClusterIssuers (for remote diagnostics)
cat <<YAML | kubectl apply -f -
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: { name: teamguess-readonly-cluster }
rules:
  - apiGroups: ["networking.k8s.io"]
    resources: ["ingressclasses"]
    verbs: ["get", "list"]
  - apiGroups: ["storage.k8s.io"]
    resources: ["storageclasses"]
    verbs: ["get", "list"]
  - apiGroups: ["cert-manager.io"]
    resources: ["clusterissuers"]
    verbs: ["get", "list"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata: { name: teamguess-readonly-cluster }
roleRef: { apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: teamguess-readonly-cluster }
subjects: [{ kind: ServiceAccount, name: $SA, namespace: $NS }]
YAML

# Long-lived token (Secret of type service-account-token)
cat <<YAML | kubectl apply -f -
apiVersion: v1
kind: Secret
metadata:
  name: $SA-token
  namespace: $NS
  annotations: { kubernetes.io/service-account.name: $SA }
type: kubernetes.io/service-account-token
YAML
for i in $(seq 1 20); do
  TOKEN=$(kubectl -n "$NS" get secret "$SA-token" -o jsonpath='{.data.token}' 2>/dev/null | base64 -d || true)
  [ -n "$TOKEN" ] && break; sleep 1
done
[ -n "${TOKEN:-}" ] || { echo "Token was not created" >&2; exit 1; }

# Remote kubeconfig: server address = the node's public IP/hostname
CLUSTER_NAME=$(kubectl config view --minify -o jsonpath='{.clusters[0].name}')
# k3s: the local kubeconfig points to 127.0.0.1 → use the public hostname for remote access
SERVER=$API_SERVER
CA=$(kubectl config view --raw --minify -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')
cat > "$OUT" <<YAML
apiVersion: v1
kind: Config
clusters:
  - name: $CLUSTER_NAME
    cluster: { server: $SERVER, certificate-authority-data: $CA }
users:
  - name: $SA
    user: { token: $TOKEN }
contexts:
  - name: teamguess
    context: { cluster: $CLUSTER_NAME, namespace: $NS, user: $SA }
current-context: teamguess
YAML
chmod 600 "$OUT"
cat > "$SECRETS_DIR/k8s-$TARGET.env" <<ENV
# Remote administration of namespace $NS (do not commit – .secrets/ is in .gitignore)
K8S_SERVER=$SERVER
K8S_NAMESPACE=$NS
K8S_TOKEN=$TOKEN
KUBECONFIG=$OUT
ENV
chmod 600 "$SECRETS_DIR/k8s-$TARGET.env"
echo "Credentials saved: $SECRETS_DIR/k8s-$TARGET.env and $OUT  (server: $SERVER)"
echo "  Note (k3s): the API certificate must include the hostname – otherwise add"
echo "  'tls-san: [$NODE]' to /etc/rancher/k3s/config.yaml on the node and run 'systemctl restart k3s'."

# Firewall: open the Kubernetes API (6443, microk8s: 16443) to the admin IPs only
API_PORT=$(echo "$SERVER" | sed -E 's#.*:([0-9]+).*#\1#'); API_PORT=${API_PORT:-6443}
if command -v ufw >/dev/null && ufw status | grep -q "Status: active"; then
  for ip in $ADMIN_IPS; do ufw allow from "$ip" to any port "$API_PORT" proto tcp comment 'k8s API teamguess admin'; done
  ufw allow 80/tcp comment 'http (letsencrypt)' ; ufw allow 443/tcp comment 'https'
  echo "ufw: port $API_PORT opened for $ADMIN_IPS only, 80/443 open."
elif command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1; then
  for ip in $ADMIN_IPS; do
    fam=ipv4; case "$ip" in *:*) fam=ipv6 ;; esac
    firewall-cmd --permanent --add-rich-rule="rule family=$fam source address=$ip port port=$API_PORT protocol=tcp accept"
  done
  firewall-cmd --permanent --add-service=http --add-service=https
  firewall-cmd --reload
  echo "firewalld: port $API_PORT opened for $ADMIN_IPS only, 80/443 open."
else
  cat <<TXT
No active ufw/firewalld found. Set the rules manually, e.g.:
$(for ip in $ADMIN_IPS; do case "$ip" in *:*) echo "  ip6tables -I INPUT -p tcp --dport $API_PORT -s $ip -j ACCEPT";; *) echo "  iptables -I INPUT -p tcp --dport $API_PORT -s $ip -j ACCEPT";; esac; done)
  iptables  -A INPUT -p tcp --dport $API_PORT -j DROP
  ip6tables -A INPUT -p tcp --dport $API_PORT -j DROP
On cloud hosts, also adjust the provider firewall (security group).
TXT
fi
echo "Locally: copy the kubeconfig to ~/TeamGuess/.secrets/, then:  bin/ktg get pods"
