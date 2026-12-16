#!/bin/bash
set -eu
umask 077
case "$1" in
 test) dir=$(mktemp -d /tmp/tablet-test.XXXXXXXX) ;;
 dev|stop) mkdir -p .local; dir="$PWD/.local" ;;
 *) exit 2 ;;
esac
data="$dir/pg"
if [ "$1" = stop ]; then exec pg_ctl -D "$data" -m fast stop; fi
if [ ! -f "$data/PG_VERSION" ]; then
 initdb -D "$data" --locale=C -E UTF8 -A trust >/dev/null
fi
chmod 700 "$dir"
if ! pg_ctl -D "$data" status >/dev/null; then
 pg_ctl -D "$data" -l "$dir/postgres.log" -o "-h '' -k '$dir'" -w start
fi
export TABLET_DATABASE_URL="host='$dir' dbname=postgres sslmode=disable"
if [ "$1" = test ]; then
 trap 'pg_ctl -D "$data" -m fast -w stop && rm -rf "$dir"' EXIT
 export TABLET_TEST_DATABASE_URL="$TABLET_DATABASE_URL"
 go test -count=1 -race -tags sdk -v ./...
elif [ "${AUTH_MODE:-}" = forward_auth ]; then
 echo "$TABLET_PUBLIC_ORIGIN/ — Authelia"
 exec "$dir/server"
else
 if [ ! -s "$dir/admin-token" ]; then openssl rand -hex 32 > "$dir/admin-token"; fi
 TABLET_ADMIN_TOKEN=$(cat "$dir/admin-token")
 export TABLET_ADMIN_TOKEN
 echo 'http://127.0.0.1:8787/ — admin token in .local/admin-token'
 exec "$dir/server"
fi
