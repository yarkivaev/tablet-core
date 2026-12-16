#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
kube=(kubectl --context central -n scada-prod-apps)
sha=$(git rev-parse HEAD)
test -z "$(git status --porcelain)"
test "$(git ls-remote origin refs/heads/main | cut -f1)" = "$sha"
test "$(gh run list --commit "$sha" --workflow test.yml --json conclusion --jq '.[0].conclusion')" = success
export DOCKER_CONFIG="$tmp/auth"
mkdir "$DOCKER_CONFIG"
registry=registry.scada.svsokol.ru
image="$registry/scada/operational_control/tablet-core"
glab config get token --host gitlab.scada.svsokol.ru | crane auth login "$registry" --username yarkivaev --password-stdin
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$tmp/registry" ./cmd/tablet-core
chmod 0555 "$tmp/registry"
COPYFILE_DISABLE=1 tar -C "$tmp" -cf "$tmp/layer.tar" registry
crane append --platform linux/amd64 -f "$tmp/layer.tar" -t "$image:$sha"
digest=$(crane digest "$image:$sha")
[[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]]
sed "s|TABLET_IMAGE|$image@$digest|" deploy/central.yaml > "$tmp/rendered"
"${kube[@]}" apply --dry-run=server -f "$tmp/rendered"
if [[ -z "$("${kube[@]}" get secret tablet-core -o name --ignore-not-found)" ]]; then
    python3 - <<'PY' | "${kube[@]}" create -f -
import json,secrets
password=secrets.token_hex(32)
print(json.dumps(dict(kind="Secret",apiVersion="v1",metadata=dict(name="tablet-core"),
    stringData=dict(password=password,proxy=secrets.token_hex(32),metrics=secrets.token_hex(32),
    dsn="postgres://postgres:"+password+"@127.0.0.1:5432/tablets?sslmode=disable"))))
PY
fi
"${kube[@]}" apply -f "$tmp/rendered"
"${kube[@]}" rollout status deployment/tablet-core --timeout=4m
