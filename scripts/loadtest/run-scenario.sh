#!/bin/sh
# Run one load-test scenario against the zab1 .. zab100 companies.
#
# Usage: scripts/loadtest/run-scenario.sh list
#        scripts/loadtest/run-scenario.sh <scenario> [options]
#
# <scenario> is a file in scripts/loadtest/scenarios/ given by full name, number or
# prefix (03, 03-mixed-tiered), or a path to any .env file.
#
# Options
#   --binary PATH   loadtest binary to copy into the pods (default ./loadtest)
#   --skip-policy   do not change txtly.company_partition_policy
#   --restart-app   after a policy change, restart the txtly-app StatefulSet instead of waiting
#   --no-wait       after a policy change, start the load straight away (the app may still
#                   use the old tier for up to 5 minutes)
#
# Steps
#   1. install the scenario's POLICY_PROFILE rows (seed-company-policy.sh)
#   2. if rows changed, make txtly-app pick them up: it caches a company's policy for
#      5 minutes, so wait that long or restart the pods
#   3. copy the binary into every loadtest pod and start it (copy-loadtest.sh)
#
# After the run: scripts/loadtest/collect-results.sh
set -eu

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
scenarios="$here/scenarios"
ns=scylla
app_sts=txtly-app
cache_wait=310

list_scenarios() {
  for f in "$scenarios"/*.env; do
    printf '%-26s %s\n' "$(basename "$f" .env)" "$(sed -n '1s/^# *//p' "$f")"
  done
}

if [ $# -lt 1 ] || [ "$1" = "-h" ] || [ "$1" = "--help" ]; then
  sed -n '2,26p' "$0" | sed 's/^# \{0,1\}//'
  exit 2
fi
if [ "$1" = "list" ]; then
  list_scenarios
  exit 0
fi

want=$1
shift
bin="$root/loadtest"
skip_policy=0
restart_app=0
wait_cache=1
while [ $# -gt 0 ]; do
  case "$1" in
    --binary)
      bin=${2:?--binary needs a path}
      shift
      ;;
    --skip-policy) skip_policy=1 ;;
    --restart-app) restart_app=1 ;;
    --no-wait) wait_cache=0 ;;
    *)
      echo "unknown option: $1" >&2
      exit 2
      ;;
  esac
  shift
done

case "$want" in
  [0-9]) want="0$want" ;; # 5 means 05
esac
if [ -f "$want" ]; then
  file=$want
else
  file=
  for f in "$scenarios/$want.env" "$scenarios/$want"-*.env; do
    if [ -f "$f" ]; then
      file=$f
      break
    fi
  done
fi
if [ -z "$file" ]; then
  echo "no scenario matches '$want'. Available:" >&2
  list_scenarios >&2
  exit 1
fi
name=$(basename "$file" .env)
echo "scenario: $name ($file)"

profile=$(sed -n 's/^POLICY_PROFILE=//p' "$file" | tail -n 1)

if [ "$skip_policy" -eq 0 ] && [ -n "$profile" ]; then
  # Same company ids as the scenario, so policy rows and traffic always match.
  COMPANY_PREFIX=$(sed -n 's/^COMPANY_PREFIX=//p' "$file" | tail -n 1)
  first=$(sed -n 's/^COMPANY_START=//p' "$file" | tail -n 1)
  pool=$(sed -n 's/^COMPANY_POOL=//p' "$file" | tail -n 1)
  export COMPANY_PREFIX="${COMPANY_PREFIX:-zab}"
  export COMPANY_FIRST="${first:-1}"
  export COMPANY_LAST=$((${first:-1} + ${pool:-100} - 1))

  set +e
  "$here/seed-company-policy.sh" "$profile"
  rc=$?
  set -e
  case "$rc" in
    0) ;;
    10)
      ready=$(kubectl get statefulset "$app_sts" -n "$ns" -o jsonpath='{.status.readyReplicas}' 2>/dev/null || true)
      if [ -z "$ready" ] || [ "$ready" = "0" ]; then
        echo "$app_sts has no running pods, so nothing has cached the old policy"
      elif [ "$restart_app" -eq 1 ]; then
        echo "restarting $app_sts so it reloads the policy"
        kubectl rollout restart statefulset "$app_sts" -n "$ns"
        kubectl rollout status statefulset "$app_sts" -n "$ns" --timeout=10m
      elif [ "$wait_cache" -eq 1 ]; then
        echo "policy changed; waiting ${cache_wait}s for the txtly-app policy cache (5 min TTL) to expire"
        echo "(use --restart-app to restart the pods instead, or --no-wait to skip)"
        sleep "$cache_wait"
      else
        echo "policy changed; not waiting. txtly-app may use the old tier for up to 5 minutes"
      fi
      ;;
    *)
      echo "policy step failed (exit $rc)" >&2
      exit "$rc"
      ;;
  esac
elif [ -n "$profile" ]; then
  echo "skipping policy step (profile $profile)"
fi

cd "$root"
./copy-loadtest.sh "$bin" "$file"
echo
echo "when it finishes: scripts/loadtest/collect-results.sh"
