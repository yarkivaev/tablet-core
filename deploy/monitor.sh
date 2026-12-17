#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
sha=$(git rev-parse HEAD)
test -z "$(git status --porcelain)"
test "$(git ls-remote origin refs/heads/main | cut -f1)" = "$sha"
test "$(gh run list --commit "$sha" --workflow test.yml --json conclusion --jq '.[0].conclusion')" = success
export DOCKER_CONFIG="$tmp/auth"
mkdir "$DOCKER_CONFIG"
registry=registry.scada.svsokol.ru
glab config get token --host gitlab.scada.svsokol.ru | crane auth login "$registry" --username yarkivaev --password-stdin
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$tmp/monitor" ./cmd/tablet-monitor
chmod 0555 "$tmp/monitor"
COPYFILE_DISABLE=1 tar -C "$tmp" -cf "$tmp/layer.tar" monitor
for cluster in central edge-2; do
  project=operational_control
  namespace=scada-prod-apps
  if [[ $cluster == edge-2 ]]; then project=sokol-scada; namespace=scada-hmi; fi
  image="$registry/scada/$project/tablet-monitor"
  crane append --platform linux/amd64 -f "$tmp/layer.tar" -t "$image:$sha"
  digest=$(crane digest "$image:$sha")
  [[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]]
  python3 deploy/monitor.py "$cluster" "$image@$digest" > "$tmp/$cluster"
  kubectl --context "$cluster" -n "$namespace" apply --dry-run=server -f "$tmp/$cluster"
done
for cluster in central edge-2; do
  namespace=scada-prod-apps
  if [[ $cluster == edge-2 ]]; then namespace=scada-hmi; fi
  kubectl --context "$cluster" -n "$namespace" apply -f "$tmp/$cluster"
  kubectl --context "$cluster" -n "$namespace" rollout status deploy/tablet-monitor --timeout=3m
done
