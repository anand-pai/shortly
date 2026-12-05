#!/bin/sh
# Per-shard Scylla load for one load-test window, from txtly-prometheus.
#
# Usage: scripts/loadtest/shard-report.sh <start> <end>
#   start, end: epoch seconds or anything `date -d` accepts ("2026-12-02 09:03:10").
#
# A hot listing partition shows up as one shard with far more writes/s (and higher
# reactor utilization) than the median shard. The skew line compares the two.
# Override the Prometheus pod with PROM_POD.
set -eu

ns=scylla
if [ $# -ne 2 ]; then
  echo "usage: $0 <start> <end>" >&2
  exit 2
fi
to_epoch() {
  case "$1" in
    *[!0-9]*) date -u -d "$1" +%s ;;
    *) echo "$1" ;;
  esac
}
start=$(to_epoch "$1")
end=$(to_epoch "$2")
range=$((end - start))
if [ "$range" -lt 60 ]; then
  echo "window is ${range}s; need at least 60s" >&2
  exit 1
fi

prom=${PROM_POD:-$(kubectl get pods -n "$ns" -o name | sed -n 's|^pod/\(txtly-prometheus-.*\)|\1|p' | head -n 1)}
if [ -z "$prom" ]; then
  echo "no txtly-prometheus pod in namespace $ns" >&2
  exit 1
fi

# Instant query evaluated at the end of the window; prints the result array as JSON.
q() {
  enc=$(jq -rn --arg q "$1" '$q|@uri')
  kubectl exec -n "$ns" "$prom" -- wget -qO- "http://localhost:9090/api/v1/query?query=$enc&time=$end" | jq -c '.data.result'
}
scalar() {
  q "$1" | jq -r 'if length == 0 then "0" else (.[0].value[1] | tonumber | (. * 100 | round) / 100 | tostring) end'
}

r="${range}s"
writes=$(q "sum by (pod, shard) (increase(scylla_database_total_writes[$r])) / $range")
util=$(q "avg by (pod, shard) (avg_over_time(scylla_reactor_utilization[$r]))")
tables=$(q "sum by (cf, pod) (increase(scylla_column_family_write_latency_count{ks=\"txtly\"}[$r])) / $range")

echo "window $(date -u -d "@$start" '+%F %T') .. $(date -u -d "@$end" '+%T') UTC (${range}s)"
echo
echo "Scylla shards: writes/s and reactor utilization, averaged over the window"
jq -rn --argjson w "$writes" --argjson u "$util" '
  def key: .metric.pod + "/" + .metric.shard;
  ($u | map({(key): (.value[1] | tonumber)}) | add // {}) as $um
  | $w | map({pod: .metric.pod, shard: (.metric.shard | tonumber), w: (.value[1] | tonumber), u: ($um[key] // 0)})
  | sort_by(.pod, .shard) as $rows
  | ($rows | map(.w) | sort) as $ws
  | ($rows | map(.u) | sort) as $us
  | def median(a): a[(a | length) / 2 | floor];
  ( "  pod                    shard   writes/s   util%",
    ($rows[] | "  \(.pod | .[0:22] | . + " " * (22 - length)) \(.shard | tostring | " " * (5 - length) + .)  \(.w | round | tostring | " " * (9 - length) + .)   \(.u | round | tostring | " " * (5 - length) + .)"),
    "",
    if ($rows | length) == 0 then "  no Scylla shard data in this window"
    else "  skew: hottest shard \($ws[-1] | round) writes/s = \(if median($ws) > 0 then ($ws[-1] / median($ws) * 10 | round / 10) else "n/a" end)x the median shard (\(median($ws) | round)); hottest util \($us[-1] | round)% vs median \(median($us) | round)%"
    end )'
echo
echo "Writes/s per txtly table per node (replica-local writes)"
jq -rn --argjson t "$tables" '
  $t | map({cf: .metric.cf, pod: (.metric.pod | sub("^scylladb-dc1-"; "") | sub("-0$"; "")), v: (.value[1] | tonumber | round)})
  | group_by(.cf)[]
  | "  \(.[0].cf | . + " " * (26 - length)) " + (sort_by(.pod) | map("\(.pod) \(.v)") | join("   "))'
echo
echo "Health over the window"
echo "  writes rate-limited  $(scalar "sum(increase(scylla_database_total_writes_rate_limited[$r]))")"
echo "  writes timed out     $(scalar "sum(increase(scylla_database_total_writes_timedout[$r]))")"
echo "  writes failed        $(scalar "sum(increase(scylla_database_total_writes_failed[$r]))")"
echo "  max throttled writes $(scalar "max_over_time(sum(scylla_storage_proxy_coordinator_current_throttled_writes)[$r:15s])")"
echo "  large partitions     +$(scalar "sum(increase(scylla_database_large_partition_exceeding_threshold[$r]))")"
echo "  txtly-app gRPC/s     $(scalar "sum(increase(grpc_server_handled_total[$r])) / $range")"
mean=$(scalar "sum(increase(grpc_server_handling_seconds_sum[$r])) / sum(increase(grpc_server_handling_seconds_count[$r])) * 1000")
echo "  txtly-app gRPC mean  ${mean} ms (server side)"
