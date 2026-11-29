package scylla

import (
	"log"
	"shortly/helpers"
	"strconv"
	"time"

	"github.com/gocql/gocql"
)

func NewScyllaSession() *gocql.Session {

	keyspace := helpers.GetEnv("SCYLLA_KEYSPACE")
	port := helpers.GetEnv("SCYLLA_PORT")
	host := helpers.GetEnv("SCYLLA_HOST")
	disableHostLookup := helpers.GetEnv("SCYLLA_DISABLE_HOST_LOOKUP")
	consistency := helpers.GetEnv("SCYLLA_CONSISTENCY")

	username := helpers.GetEnv("SCYLLA_USERNAME")
	password := helpers.GetEnv("SCYLLA_PASSWORD")

	cluster := gocql.NewCluster(host)
	cluster.Keyspace = keyspace
	cluster.Port, _ = strconv.Atoi(port)
	cluster.DisableInitialHostLookup = disableHostLookup == "true"
	cluster.Consistency = gocql.ParseConsistency(consistency)
	cluster.Timeout = 5 * time.Second

	// Send each request to a replica that owns its partition key (token-aware),
	// falling back to DC-local round-robin when routing info is unavailable.
	localDC := helpers.GetEnv("SCYLLA_LOCAL_DC")
	if localDC == "" {
		localDC = "dc1"
	}
	cluster.PoolConfig.HostSelectionPolicy = gocql.TokenAwareHostPolicy(gocql.DCAwareRoundRobinPolicy(localDC))

	// Retry once on another host, e.g. when a node is down. gocql only retries a
	// write that may have executed if every statement in it is marked idempotent.
	cluster.RetryPolicy = &gocql.SimpleRetryPolicy{NumRetries: 1}
	cluster.Authenticator = gocql.PasswordAuthenticator{
		Username: username,
		Password: password,
	}

	session, err := cluster.CreateSession()
	if err != nil {
		log.Fatalf("Error create scylla session : %v", err)
	}

	if err := session.Ready(); err != nil {
		log.Fatalf("CQL Session in-active : %v", err)
	}

	log.Println("Scylla DB Connected!")
	return session
}
