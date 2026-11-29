#!/bin/sh
# Copy a locally built loadtest binary into every loadtest pod and start it.
# The pods must already be running: kubectl apply -f k8s/poc/txtly-loadtest.yaml
# Usage: ./copy-loadtest.sh [binary]
set -eu

ns=scylla
label=app=txtly-loadtest
bin=${1:-loadtest}

if [ ! -f "$bin" ]; then
  echo "missing binary: $bin" >&2
  echo "build it where Go is installed: CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o loadtest ./cmd/loadtest" >&2
  exit 1
fi

pods=$(kubectl get pods -n "$ns" -l "$label" --field-selector=status.phase=Running -o name | sed 's|^pod/||')
if [ -z "$pods" ]; then
  echo "no running pods with label $label in namespace $ns" >&2
  exit 1
fi

start_pod() {
  pod=$1
  kubectl exec -n "$ns" "$pod" -- mkdir -p /code
  kubectl cp "$bin" "$ns/$pod:/code/loadtest"
  kubectl exec -n "$ns" "$pod" -- chmod 755 /code/loadtest
  # Seed differs per pod (from the pod name) so pods do not generate identical URLs and company picks.
  kubectl exec -n "$ns" "$pod" -- sh -c 'sms_arg=
if [ -n "${SMS_PERCENT:-}" ]; then
  sms_arg="--sms-percent $SMS_PERCENT"
fi
seed=$(printf "%s" "$POD_NAME" | cksum | cut -d" " -f1)
nohup /code/loadtest \
  --grpc-addr "$GRPC_ADDR" \
  --http-base "$HTTP_BASE" \
  --rps "$RPS" \
  --write-percent "$WRITE_PERCENT" \
  $sms_arg \
  --duration "$DURATION" \
  --company-pool "$COMPANY_POOL" \
  --workers "$WORKERS" \
  --grpc-conns "$GRPC_CONNS" \
  --http-conns "$HTTP_CONNS" \
  --warmup-slugs "$WARMUP_SLUGS" \
  --report-interval "$REPORT_INTERVAL" \
  --seed "$seed" \
  > /tmp/loadtest.log 2>&1 &'
  echo "started $pod"
}

# Run in parallel so the pods start close together and the combined load is steady.
pids=
for pod in $pods; do
  start_pod "$pod" &
  pids="$pids $!"
done
fail=0
for pid in $pids; do
  wait "$pid" || fail=1
done
if [ "$fail" -ne 0 ]; then
  echo "one or more pods failed to start" >&2
  exit 1
fi

echo "follow with: kubectl exec -n $ns <pod> -- tail -f /tmp/loadtest.log"
echo "pods:"
echo "$pods"
