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

usage() {
  cat <<'EOF'
Usage: scripts/loadtest/run-scenario.sh <scenario|list> [options]

  <scenario>       number (5), name (05-whale-burst-tiered) or path to a .env file
  --binary PATH    loadtest binary to copy into the pods (default ./loadtest)
  --total-rps N    replace the scenario's TOTAL_RPS
  --duration D     replace the scenario's DURATION (Go duration, e.g. 5m)
  --skip-policy    do not touch txtly.company_partition_policy
  --no-wait        after a policy change, do not wait for the 5 min app policy cache
  --restart-app    restart txtly-app instead of waiting (only if the pods start the app themselves)
EOF
}

if [ $# -lt 1 ] || [ "$1" = "-h" ] || [ "$1" = "--help" ]; then
  usage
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
    --total-rps)
      export TOTAL_RPS_OVERRIDE=${2:?--total-rps needs a number}
      shift
      ;;
    --duration)
      export DURATION_OVERRIDE=${2:?--duration needs a value like 5m}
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
