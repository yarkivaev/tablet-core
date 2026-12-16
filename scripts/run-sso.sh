#!/bin/bash
set -eu
umask 077
export AUTH_MODE=forward_auth ADMIN_GROUP=tablet-admins TABLET_PUBLIC_ORIGIN=https://tablet.localhost:9443
export TABLET_PROXY_SECRET="$(cat .local/proxy-secret)"
export TABLET_METRICS_TOKEN="$(cat .local/metrics-token)"
export TABLET_FACT_SERVERS="${TABLET_FACT_SERVERS:-https://test.scada.svsokol.ru/fact}"
export TABLET_HMI_ORIGINS="${TABLET_HMI_ORIGINS:-http://192.168.5.97:30080}"
unset TABLET_ADMIN_TOKEN
pids=()
cleanup(){
    trap - EXIT INT TERM
    kill "${pids[@]}" 2>/dev/null || true
    wait || true
}
trap cleanup EXIT
trap 'exit 0' INT TERM
.local/authelia --config .local/configuration.yml >.local/portal.log 2>&1 &
pids+=("$!")
nginx -e "$PWD/.local/nginx.log" -p "$PWD/.local/" -c "$PWD/.local/nginx.conf" &
pids+=("$!")
bash scripts/postgres.sh dev &
pids+=("$!")
while sleep 2; do
    for pid in "${pids[@]}"; do
        if ! kill -0 "$pid" 2>/dev/null; then
            echo 'Check .local/portal.log, .local/nginx.log and server output' >&2
            exit 1
        fi
    done
done
