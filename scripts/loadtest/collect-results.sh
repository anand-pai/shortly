#!/bin/sh
# Save every loadtest pod's log before the pods are deleted or restarted.
#
# Usage: scripts/loadtest/collect-results.sh [output-dir]
#
# Writes <output-dir>/<scenario>-<time>/<pod>.log and <pod>.scenario (default output-dir
# is ./loadtest-results), then prints each pod's per-group summary lines.
# Each log holds the progress lines, the final report and the JSON summary.
set -eu

ns=scylla
label=app=txtly-loadtest
out=${1:-loadtest-results}

pods=$(kubectl get pods -n "$ns" -l "$label" -o name | sed 's|^pod/||')
if [ -z "$pods" ]; then
  echo "no pods with label $label in namespace $ns" >&2
  exit 1
fi

first=$(echo "$pods" | head -n 1)
scenario=$(kubectl exec -n "$ns" "$first" -- cat /tmp/loadtest.scenario 2>/dev/null | cut -d' ' -f1 || true)
dir="$out/${scenario:-run}-$(date +%Y%m%d-%H%M%S)"
mkdir -p "$dir"

for pod in $pods; do
  kubectl exec -n "$ns" "$pod" -- cat /tmp/loadtest.log >"$dir/$pod.log" 2>/dev/null || echo "no log in $pod" >&2
  kubectl exec -n "$ns" "$pod" -- cat /tmp/loadtest.scenario >"$dir/$pod.scenario" 2>/dev/null || true
done
echo "saved to $dir"

for f in "$dir"/*.log; do
  echo
  echo "== $(basename "$f" .log)"
  # The final report: totals, then one block per company group.
  sed -n '/^target /,/^p50\/p95\/p99/p' "$f"
done
