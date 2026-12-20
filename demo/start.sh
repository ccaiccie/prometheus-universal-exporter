#!/bin/sh
# Starts what the demo records (docs/DEMO.md): the fake backends of
# demo/feed, one Target Allocator and two exporters, all on 127.0.0.1. The
# demo's Postgres must already answer on 127.0.0.1:55432 with demo/conf/init.sql
# loaded (CI runs it as a service container). BIN is the folder with the
# prometheus-universal-exporter and pue-allocator binaries, built with the
# discovery_rules tag; OUT gets the logs.
#
# The fake cluster's service account goes where Kubernetes mounts it, so the
# allocator and the exporters find the cluster as a pod does. That folder
# needs root, as CI's runner has.
set -eu
cd "$(dirname "$0")"
BIN=${BIN:?BIN is the folder of the binaries}
OUT=${OUT:-/tmp/pue-demo}
SA=/var/run/secrets/kubernetes.io/serviceaccount
mkdir -p "$OUT"
sudo mkdir -p "$SA"
sudo chown "$(id -u)" "$SA"
export KUBERNETES_SERVICE_HOST=127.0.0.1 KUBERNETES_SERVICE_PORT=8443
go run ./feed -kube-dir "$SA" >"$OUT/feed.log" 2>&1 &
for _ in $(seq 120); do
  curl -fsS -o /dev/null http://127.0.0.1:8190/sd/nodes && break
  sleep 1
done
cd conf
"$BIN/pue-allocator" --config.file=config.yaml \
  --static-targets-file=static-targets.yaml --probe-targets-file=probe-targets.yaml \
  --web.listen-address=127.0.0.1:8090 --settle=3s --heartbeat.interval=3s \
  >"$OUT/allocator.log" 2>&1 &
cd ..
for i in 1 2; do
  mkdir -p "$OUT/cache$i"
  "$BIN/prometheus-universal-exporter" --allocator.url=http://127.0.0.1:8090 \
    --allocator.member="exporter-$i" --allocator.cache-dir="$OUT/cache$i" \
    --allocator.advertise="127.0.0.1:818$i" --web.listen-address="127.0.0.1:818$i" \
    --web.debug=full --web.status-refresh=5s >"$OUT/exporter-$i.log" 2>&1 &
done
for port in 8090 8181 8182; do
  for _ in $(seq 60); do
    curl -fsS -o /dev/null "http://127.0.0.1:$port/ready" && break
    sleep 1
  done
done
echo "the demo is up: allocator on 127.0.0.1:8090, exporters on 127.0.0.1:8181 and 127.0.0.1:8182"
