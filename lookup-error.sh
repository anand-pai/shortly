for p in $(kubectl -n scylla get pods -l app=txtly-app -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}'); do
  echo "== $p"
  kubectl -n scylla exec "$p" -- sh -c 'grep -E "lookup failed|not redirectable|error|Error" /tmp/mainfile.log | tail -n 15' || true
done