package repository

import (
	"context"
	"hash/fnv"
	"sync"
	"time"

	"github.com/gocql/gocql"
)

// BucketUnit is the time granularity of the time_bucket partition key column.
type BucketUnit string

const (
	BucketMonthly BucketUnit = "MONTHLY"
	BucketDaily   BucketUnit = "DAILY"
	BucketHourly  BucketUnit = "HOURLY"
)

const (
	defaultPolicyTable = "company_partition_policy"

	// A company with no policy row is Tier S.
	defaultWriteShards = 1
	maxWriteShards     = 32

	policyCacheTTL      = 5 * time.Minute
	policyErrorCacheTTL = 5 * time.Second
	policyLoadTimeout   = time.Second
	policyCacheMaxSize  = 100_000
)

// Format returns the bucket key for t, for example 202612, 20261201 or 2026120113.
// An unknown unit formats as monthly.
func (u BucketUnit) Format(t time.Time) string {
	t = t.UTC()
	switch u {
	case BucketDaily:
		return t.Format("20060102")
	case BucketHourly:
		return t.Format("2006010215")
	default:
		return t.Format("200601")
	}
}

func parseBucketUnit(s string) (BucketUnit, bool) {
	switch BucketUnit(s) {
	case BucketMonthly, BucketDaily, BucketHourly:
		return BucketUnit(s), true
	}
	return "", false
}

// PartitionPolicy is one epoch of a company's partitioning tier. It applies to
// timestamps at or after EffectiveFrom, until the next epoch begins.
type PartitionPolicy struct {
	EffectiveFrom time.Time
	BucketUnit    BucketUnit
	WriteShards   int
}

// DefaultPartitionPolicy is Tier S: monthly buckets, one write shard.
func DefaultPartitionPolicy() PartitionPolicy {
	return PartitionPolicy{BucketUnit: BucketMonthly, WriteShards: defaultWriteShards}
}

// ShardFor picks the write shard for a slug. Slugs are already uniformly
// distributed, so a plain hash spreads writes evenly over 0..WriteShards-1.
func (p PartitionPolicy) ShardFor(slug string) int16 {
	if p.WriteShards <= 1 {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(slug))
	return int16(h.Sum32() % uint32(p.WriteShards))
}

// selectPolicy returns the epoch active at t. policies must be sorted by
// EffectiveFrom, newest first. With no epoch at or before t it returns Tier S.
func selectPolicy(policies []PartitionPolicy, t time.Time) PartitionPolicy {
	for _, p := range policies {
		if !p.EffectiveFrom.After(t) {
			return p
		}
	}
	return DefaultPartitionPolicy()
}

type policyEntry struct {
	policies  []PartitionPolicy
	expiresAt time.Time
}

// policyResolver reads company_partition_policy and caches the epochs of each
// company in memory, including the absence of any row.
type policyResolver struct {
	session *gocql.Session
	now     func() time.Time

	mu      sync.RWMutex
	entries map[string]policyEntry
}

func newPolicyResolver(session *gocql.Session) *policyResolver {
	return &policyResolver{
		session: session,
		now:     time.Now,
		entries: make(map[string]policyEntry),
	}
}

// Policies returns the company's epochs, newest first. A failed lookup never
// fails the caller: it serves the last known epochs, or Tier S if there are none,
// and retries after a short delay.
func (r *policyResolver) Policies(ctx context.Context, companyID string) []PartitionPolicy {
	now := r.now()

	r.mu.RLock()
	entry, ok := r.entries[companyID]
	r.mu.RUnlock()
	if ok && now.Before(entry.expiresAt) {
		return entry.policies
	}

	policies, err := r.load(ctx, companyID)
	ttl := policyCacheTTL
	if err != nil {
		policies = entry.policies // nil when nothing was cached
		ttl = policyErrorCacheTTL
	}

	r.mu.Lock()
	if len(r.entries) >= policyCacheMaxSize {
		r.entries = make(map[string]policyEntry)
	}
	r.entries[companyID] = policyEntry{policies: policies, expiresAt: now.Add(ttl)}
	r.mu.Unlock()

	return policies
}

func (r *policyResolver) load(ctx context.Context, companyID string) ([]PartitionPolicy, error) {
	ctx, cancel := context.WithTimeout(ctx, policyLoadTimeout)
	defer cancel()

	iter := r.session.Query(
		`SELECT effective_from, bucket_unit, write_shards FROM `+defaultPolicyTable+` WHERE company_id = ?`,
		companyID,
	).WithContext(ctx).Iter()

	var (
		policies []PartitionPolicy
		from     time.Time
		unit     string
		shards   int16
	)
	for iter.Scan(&from, &unit, &shards) {
		bucketUnit, ok := parseBucketUnit(unit)
		if !ok || shards < 1 || shards > maxWriteShards {
			continue // ignore a malformed epoch rather than mis-route writes
		}
		policies = append(policies, PartitionPolicy{
			EffectiveFrom: from.UTC(),
			BucketUnit:    bucketUnit,
			WriteShards:   int(shards),
		})
	}
	if err := iter.Close(); err != nil {
		return nil, err
	}
	// The table clusters by effective_from DESC, so policies is already newest first.
	return policies, nil
}
