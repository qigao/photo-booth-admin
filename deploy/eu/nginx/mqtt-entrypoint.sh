#!/bin/sh
set -eu

: "${ADMIN_DOMAIN:?ADMIN_DOMAIN is required}"
: "${FLOWIE_MQTT_PORT:?FLOWIE_MQTT_PORT is required}"
: "${MQTT_TLS_PORT:?MQTT_TLS_PORT is required}"

mkdir -p /etc/nginx/stream.d
envsubst '${ADMIN_DOMAIN} ${FLOWIE_MQTT_PORT} ${MQTT_TLS_PORT}' \
  < /etc/nginx/mqtt.conf.template > /etc/nginx/stream.d/mqtt.conf

exec /docker-entrypoint.sh "$@"
