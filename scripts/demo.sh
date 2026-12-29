#!/usr/bin/env bash
# Runs simulated devices through a live push, an offline update and detection.
set -euo pipefail
source "$(dirname "$0")/env.sh"
cd "$ROOT"
N="${N:-6}"

put() { curl -sf -X PUT "$API_URL/devices/$1/settings" -d "$2" >/dev/null; }
show() {
  for i in $(seq 1 "$N"); do
    curl -sf "$API_URL/devices/$(printf 'door-%03d' "$i")/settings"
  done
}
step() { printf '\n==> %s\n' "$1"; }

go build -o bin/simulator ./cmd/simulator

step "Connecting $N devices (they drop offline after 12s, for 10s)"
bin/simulator -n "$N" -url "$API_URL" -drop-after 12s -offline-for 10s &
SIM=$!
trap 'kill $SIM 2>/dev/null || true' EXIT
sleep 3

step "Gateway replica holding each device, from Redis"
for i in $(seq 1 "$N"); do
  key="device:$(printf 'door-%03d' "$i"):gateway"
  echo "$key -> $(kubectl -n device-fleet exec deploy/redis -- redis-cli get "$key")"
done

step "Changing settings while the devices are online"
for i in $(seq 1 "$N"); do put "$(printf 'door-%03d' "$i")" '{"unlock_seconds":5,"night_mode":false}'; done
sleep 1
show

step "Waiting for the devices to go offline, then changing settings again"
sleep 8
for i in $(seq 1 "$N"); do put "$(printf 'door-%03d' "$i")" '{"unlock_seconds":8,"night_mode":true}'; done
echo "acked_version is behind version:"
show

step "Waiting for the devices to reconnect and catch up"
sleep 11
show

step "Detection events for door-001"
for _ in $(seq 1 30); do
  events="$(curl -sf "$API_URL/devices/door-001/events?limit=1")"
  case "$events" in *snapshot_id*) break ;; esac
  sleep 1
done
echo "$events"
