# Load the target configuration: TARGET=<target> → .secrets/targets/$TARGET.env (or deploy/targets/$TARGET.env).
# Without TARGET, the only file in .secrets/targets/ is used. Environment variables that are already set take
# precedence (e.g. HOST=… ./02-setup.sh). Template: deploy/targets/example.env.
_tg_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SECRETS_DIR=${SECRETS_DIR:-$(cd "$_tg_dir/../.." && pwd)/.secrets}
if [ -z "${TARGET:-}" ]; then
  _tg_files=("$SECRETS_DIR"/targets/*.env)
  if [ ${#_tg_files[@]} -eq 1 ] && [ -f "${_tg_files[0]}" ]; then TARGET=$(basename "${_tg_files[0]}" .env)
  else echo "Set TARGET=<target> (files in .secrets/targets/, template deploy/targets/example.env)" >&2; exit 1; fi
fi
TARGET_FILE="$SECRETS_DIR/targets/$TARGET.env"
[ -f "$TARGET_FILE" ] || TARGET_FILE="$_tg_dir/$TARGET.env"
[ -f "$TARGET_FILE" ] || { echo "Unknown target '$TARGET' (.secrets/targets/*.env)" >&2; exit 1; }
while IFS='=' read -r k v; do
  [[ $k =~ ^[A-Z_]+$ ]] || continue
  v=${v%%#*}; v=$(echo "$v" | sed -E 's/[[:space:]]+$//; s/^"(.*)"$/\1/')
  [ -z "${!k+x}" ] && export "$k=$v"
done < "$TARGET_FILE"
export TARGET SECRETS_DIR
unset _tg_dir _tg_files
