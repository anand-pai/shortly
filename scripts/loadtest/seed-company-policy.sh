#!/bin/sh
# Install txtly.company_partition_policy rows for the load-test companies (zab1 .. zab100).
#
# Usage: scripts/loadtest/seed-company-policy.sh <profile> [--dry-run]
#
# Profiles
#   tier-s   no rows for any load-test company, so every one runs on the default Tier S
#            (MONTHLY x 1 shard).
#   tiered   zab1        Tier XL  HOURLY x 32 shards
#            zab2-zab11  Tier L   DAILY  x 8 shards
#            others      no row (Tier S)
#   show     print the current rows for the load-test companies and change nothing.
#
# --dry-run prints the CQL and does not touch the cluster.
#
# Exit status: 0 when nothing changed (or dry-run/show), 10 when rows were changed.
# txtly-app pods cache a company's policy for 5 minutes, so after a change the new tier
# only applies once the cache expires or the pods restart. run-scenario.sh handles that.
#
# Only rows for the load-test company ids are touched. Overridable through the
# environment: COMPANY_PREFIX COMPANY_FIRST COMPANY_LAST XL_FROM XL_TO XL_SHARDS
# L_FROM L_TO L_SHARDS KEYSPACE NS SCYLLA_POD SCYLLA_CONTAINER CQL_USER CQL_PASSWORD.
set -eu

profile=${1:-}
dry_run=0
if [ "${2:-}" = "--dry-run" ]; then
  dry_run=1
elif [ -n "${2:-}" ]; then
  echo "unexpected argument: $2" >&2
  exit 2
fi

case "$profile" in
  tier-s | tiered | show) ;;
  *)
    echo "usage: $0 <tier-s|tiered|show> [--dry-run]" >&2
    exit 2
    ;;
esac

prefix=${COMPANY_PREFIX:-zab}
first=${COMPANY_FIRST:-1}
last=${COMPANY_LAST:-100}
xl_from=${XL_FROM:-1}
xl_to=${XL_TO:-1}
xl_shards=${XL_SHARDS:-32}
l_from=${L_FROM:-2}
l_to=${L_TO:-11}
l_shards=${L_SHARDS:-8}
ks=${KEYSPACE:-txtly}
ns=${NS:-scylla}
pod=${SCYLLA_POD:-scylladb-dc1-rack1-0}
container=${SCYLLA_CONTAINER:-scylla}
cql_user=${CQL_USER:-cassandra}
cql_password=${CQL_PASSWORD:-cassandra}
# Applies to every timestamp the load test writes.
epoch="2000-01-01 00:00:00+0000"
table="$ks.company_partition_policy"

# Each company gets either one INSERT or one DELETE, never both, so a delete tombstone
# cannot shadow an insert when coordinators have slightly different clocks.
generate_cql() {
  i=$first
  while [ "$i" -le "$last" ]; do
    unit=
    shards=
    if [ "$profile" = "tiered" ]; then
      if [ "$i" -ge "$xl_from" ] && [ "$i" -le "$xl_to" ]; then
        unit=HOURLY
        shards=$xl_shards
      elif [ "$i" -ge "$l_from" ] && [ "$i" -le "$l_to" ]; then
        unit=DAILY
        shards=$l_shards
      fi
    fi
    if [ -n "$unit" ]; then
      echo "INSERT INTO $table (company_id, effective_from, bucket_unit, write_shards) VALUES ('$prefix$i', '$epoch', '$unit', $shards);"
    else
      echo "DELETE FROM $table WHERE company_id = '$prefix$i';"
    fi
    i=$((i + 1))
  done
}

cqlsh_pod() {
  kubectl exec -i -n "$ns" "$pod" -c "$container" -- cqlsh -u "$cql_user" -p "$cql_password" "$@"
}

# Current rows for the load-test companies, one per line, sorted.
current_rows() {
  cqlsh_pod -e "SELECT company_id, effective_from, bucket_unit, write_shards FROM $table;" 2>/dev/null |
    awk -F'|' -v p="$prefix" '
      NF >= 4 {
        for (i = 1; i <= 4; i++) gsub(/^ +| +$/, "", $i)
        if ($1 ~ "^" p "[0-9]+$") printf "  %-8s %s  %-8s %s shards\n", $1, $2, $3, $4
      }' |
    sort -V
}

if [ "$profile" = "show" ]; then
  echo "partition policy rows for $prefix$first .. $prefix$last (none means default Tier S):"
  rows=$(current_rows)
  if [ -z "$rows" ]; then
    echo "  (no rows)"
  else
    echo "$rows"
  fi
  exit 0
fi

cql=$(generate_cql)
if [ "$dry_run" -eq 1 ]; then
  echo "$cql"
  exit 0
fi

before=$(current_rows)
echo "$cql" | cqlsh_pod >/dev/null
after=$(current_rows)

if [ "$before" = "$after" ]; then
  echo "policy profile '$profile': already in place, no change"
  exit 0
fi

rows=$(echo "$after" | grep -c . || true)
echo "policy profile '$profile': applied, $rows company rows now in $table"
if [ "$rows" -gt 0 ]; then
  echo "$after"
fi
exit 10
