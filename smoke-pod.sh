for i in $(seq 0 19); do
  kubectl exec -n scylla txtly-app-$i -- grep -q ':1F90 ' /proc/net/tcp /proc/net/tcp6 \
    && echo "txtly-app-$i up" || echo "txtly-app-$i down"
done