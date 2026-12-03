# Detect the target from the local hostname (for scripts that run on the cluster node):
# without TARGET, the target whose NODE matches the hostname is chosen (short-name comparison).
if [ -z "${TARGET:-}" ]; then
  _host=$(hostname -f 2>/dev/null || hostname); _host=${_host%%.*}
  _root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
  for _f in "${SECRETS_DIR:-$_root/.secrets}"/targets/*.env; do
    [ -f "$_f" ] || continue
    _node=$(sed -nE 's/^NODE=([^[:space:]#]+).*/\1/p' "$_f")
    if [ "${_node%%.*}" = "$_host" ]; then TARGET=$(basename "$_f" .env); break; fi
  done
  [ -n "${TARGET:-}" ] || { echo "No target for host '$_host' in .secrets/targets/*.env – specify TARGET=<target>." >&2; exit 1; }
  echo "Target detected: $TARGET (host $_host)"
  unset _host _f _node _root
fi
