for i in $(seq 1 3); do
  echo "Disk utilization for scylladb-dc1-rack$i-0:"
  kubectl exec -it scylladb-dc1-rack$i-0 -- df -h /var/lib/scylla  
done