#!/usr/bin/env bash
# Bootstraps the broker's dynamic-security database (mqtt/state/, gitignored):
#   - ground-guard-api: dynsec admin (creates device users at claim/register)
#     plus role "api" (publish commands, read every device topic);
#   - role "device": a device user may publish only its own
#     telemetry/state/events and read only its own commands (%u = its UID).
# Device users themselves are created by the API, never here.
#
#   MQTT_PASSWORD=... scripts/mqtt-init.sh      (defaults to the value in app.env)
#   FORCE=1 scripts/mqtt-init.sh                (recreate: DROPS every device user)
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DIR="$ROOT/mqtt/state"
FILE="$DIR/dynamic-security.json"
IMAGE=eclipse-mosquitto:2
API_USER="${MQTT_USERNAME:-ground-guard-api}"

if [ -z "${MQTT_PASSWORD:-}" ] && [ -f "$ROOT/app.env" ]; then
  MQTT_PASSWORD="$(grep -E '^MQTT_PASSWORD=' "$ROOT/app.env" | head -1 | cut -d= -f2-)"
fi
[ -n "${MQTT_PASSWORD:-}" ] || { echo "MQTT_PASSWORD is required"; exit 1; }

mkdir -p "$DIR"
if [ -f "$FILE" ] && [ "${FORCE:-}" != "1" ]; then
  echo "$FILE já existe; mantendo (FORCE=1 recria e apaga os usuários dos dispositivos)."
else
  rm -f "$FILE"
  docker run --rm -v "$DIR":/d -e PW="$MQTT_PASSWORD" -e U="$API_USER" $IMAGE \
    sh -c 'mosquitto_ctrl dynsec init /d/dynamic-security.json "$U" "$PW" >/dev/null'
  echo "Banco dynsec criado com o usuário $API_USER."
fi

# Apply roles through a throwaway broker on the same file (idempotent:
# "already exists" answers are expected on re-runs).
NAME="gg-mqtt-init-$$"
CONF="$(mktemp)"
printf 'per_listener_settings false\nallow_anonymous false\nplugin /usr/lib/mosquitto_dynamic_security.so\nplugin_opt_config_file /d/dynamic-security.json\nlistener 1883 127.0.0.1\n' > "$CONF"
docker run -d --name "$NAME" -v "$DIR":/d -v "$CONF":/mosquitto/config/mosquitto.conf:ro $IMAGE >/dev/null
trap 'docker rm -f "$NAME" >/dev/null 2>&1; rm -f "$CONF"' EXIT
sleep 1

ctrl() {
  docker exec -e PW="$MQTT_PASSWORD" -e U="$API_USER" "$NAME" sh -c \
    'mosquitto_ctrl -h 127.0.0.1 -u "$U" -P "$PW" dynsec "$@" 2>&1 | grep -v -e "without encryption" -e "configuration changes" -e "^$" || true' _ "$@"
}

ctrl createRole api
ctrl addRoleACL api publishClientSend 'ground-guard/#' allow
ctrl addRoleACL api publishClientReceive 'ground-guard/#' allow
ctrl addRoleACL api subscribePattern 'ground-guard/#' allow
ctrl addClientRole "$API_USER" api

ctrl createRole device
for t in telemetry state events; do
  ctrl addRoleACL device publishClientSend "ground-guard/devices/%u/$t" allow
done
# subscribePattern, not subscribeLiteral: only patterns expand %u.
ctrl addRoleACL device subscribePattern 'ground-guard/devices/%u/commands' allow
ctrl addRoleACL device publishClientReceive 'ground-guard/devices/%u/commands' allow

# Nothing may subscribe or publish unless a role grants it.
ctrl setDefaultACLAccess publishClientSend deny
ctrl setDefaultACLAccess publishClientReceive deny
ctrl setDefaultACLAccess subscribe deny

docker run --rm -v "$DIR":/d $IMAGE sh -c 'chown -R 1883:1883 /d && chmod 700 /d && chmod 600 /d/dynamic-security.json' || true
echo "Papéis api/device aplicados. Reinicie o broker: docker compose up -d mosquitto"
