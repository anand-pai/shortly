#!/bin/sh
# Copy a locally built loadtest binary into every loadtest pod and start it.
# The pods must already be running: kubectl apply -f k8s/poc/txtly-loadtest.yaml
#
# Usage: ./copy-loadtest.sh [binary] [scenario.env]
#
# A scenario file (see scripts/loadtest/scenarios/) is KEY=VALUE lines. Each key
# overrides that environment variable in the pods for this run, on top of the values in
# k8s/poc/txtly-loadtest.yaml. TOTAL_RPS is the cluster-wide target; it is divided by the
# number of running pods to set each pod's RPS. POLICY_PROFILE is only used by
# scripts/loadtest/run-scenario.sh and is not sent to the pods.
#
# TOTAL_RPS_OVERRIDE and DURATION_OVERRIDE in the environment replace the scenario's
# TOTAL_RPS and DURATION, so every scenario can be run at a lower rate or for less time.
set -eu

ns=scylla
label=app=txtly-loadtest
bin=${1:-loadtest}
scenario=${2:-}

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
pod_count=$(echo "$pods" | wc -l | tr -d ' ')

# overrides is a space separated KEY=VALUE list passed to `env` inside each pod.
overrides=
scenario_name=
if [ -n "$scenario" ]; then
  if [ ! -f "$scenario" ]; then
    echo "missing scenario file: $scenario" >&2
    exit 1
  fi
  scenario_name=$(basename "$scenario" .env)
  total_rps=
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      '' | '#'*) continue ;;
    esac
    key=${line%%=*}
    value=${line#*=}
    case "$key" in
      '' | *[!A-Z0-9_]*)
        echo "$scenario: bad line (want KEY=VALUE): $line" >&2
        exit 1
        ;;
    esac
    case "$value" in
      *[[:space:]]*)
        echo "$scenario: value for $key must not contain spaces: $value" >&2
        exit 1
        ;;
    esac
    case "$key" in
      TOTAL_RPS) total_rps=$value ;;
      POLICY_PROFILE) ;;
      *) overrides="$overrides $key=$value" ;;
    esac
  done <"$scenario"
  if [ -n "${TOTAL_RPS_OVERRIDE:-}" ]; then
    echo "scenario $scenario_name: TOTAL_RPS ${total_rps:-unset} overridden to $TOTAL_RPS_OVERRIDE"
    total_rps=$TOTAL_RPS_OVERRIDE
  fi
  if [ -n "${DURATION_OVERRIDE:-}" ]; then
    echo "scenario $scenario_name: DURATION overridden to $DURATION_OVERRIDE"
    overrides="$overrides DURATION=$DURATION_OVERRIDE"
  fi
  if [ -n "$total_rps" ]; then
    case "$total_rps" in
      '' | *[!0-9]*)
        echo "$scenario: TOTAL_RPS must be a whole number, got $total_rps" >&2
        exit 1
        ;;
    esac
    per_pod=$((total_rps / pod_count))
    if [ "$per_pod" -lt 1 ]; then
      echo "$scenario: TOTAL_RPS $total_rps is too low for $pod_count pods" >&2
      exit 1
    fi
    overrides="$overrides RPS=$per_pod"
    echo "scenario $scenario_name: TOTAL_RPS $total_rps over $pod_count pods = $per_pod rps per pod"
  fi
  overrides="$overrides SCENARIO=$scenario_name"
fi

start_pod() {
  pod=$1
  kubectl exec -n "$ns" "$pod" -- mkdir -p /code
  # A second start while the first run is still going would double the load.
  kubectl exec -n "$ns" "$pod" -- sh -c 'if [ -f /tmp/loadtest.pid ] && kill -0 "$(cat /tmp/loadtest.pid)" 2>/dev/null; then echo "loadtest is still running in this pod (pid $(cat /tmp/loadtest.pid))" >&2; exit 1; fi'
  kubectl cp "$bin" "$ns/$pod:/code/loadtest"
  kubectl exec -n "$ns" "$pod" -- chmod 755 /code/loadtest
  # Seed differs per pod (from the pod name) so pods do not generate identical URLs and company picks.
  # $overrides is left unquoted on purpose: each KEY=VALUE becomes its own argument to env.
  # shellcheck disable=SC2086
  kubectl exec -n "$ns" "$pod" -- env $overrides sh -c 'sms_arg=
if [ -n "${SMS_PERCENT:-}" ]; then
  sms_arg="--sms-percent $SMS_PERCENT"
fi
mix_arg=
if [ -n "${COMPANY_MIX:-}" ]; then
  mix_arg="--company-mix $COMPANY_MIX"
fi
other_arg=
if [ -n "${OTHER_CHANNEL_PERCENT:-}" ]; then
  other_arg="--other-channel-percent $OTHER_CHANNEL_PERCENT"
fi
seed=$(printf "%s" "$POD_NAME" | cksum | cut -d" " -f1)
echo "${SCENARIO:-none} rps=$RPS write=$WRITE_PERCENT sms=${SMS_PERCENT:-} duration=$DURATION company=${COMPANY_PREFIX:-z}${COMPANY_START:-0}+${COMPANY_POOL} mix=${COMPANY_MIX:-uniform}" > /tmp/loadtest.scenario
nohup /code/loadtest \
  --grpc-addr "$GRPC_ADDR" \
  --http-base "$HTTP_BASE" \
  --rps "$RPS" \
  --write-percent "$WRITE_PERCENT" \
  $sms_arg \
  $other_arg \
  --duration "$DURATION" \
  --company-pool "$COMPANY_POOL" \
  --company-prefix "${COMPANY_PREFIX:-z}" \
  --company-start "${COMPANY_START:-0}" \
  $mix_arg \
  --workers "$WORKERS" \
  --grpc-conns "$GRPC_CONNS" \
  --http-conns "$HTTP_CONNS" \
  --warmup-slugs "$WARMUP_SLUGS" \
  --report-interval "$REPORT_INTERVAL" \
  --seed "$seed" \
  > /tmp/loadtest.log 2>&1 &
echo $! > /tmp/loadtest.pid'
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
