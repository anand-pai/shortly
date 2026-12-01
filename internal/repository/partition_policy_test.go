package repository

import (
	"errors"
	"testing"
	"time"
)

func TestBucketUnitFormat(t *testing.T) {
	ts := time.Date(2026, time.December, 1, 13, 45, 10, 0, time.UTC)
	tests := []struct {
		unit BucketUnit
		want string
	}{
		{BucketMonthly, "202612"},
		{BucketDaily, "20261201"},
		{BucketHourly, "2026120113"},
		{BucketUnit("bogus"), "202612"},
	}
	for _, tt := range tests {
		if got := tt.unit.Format(ts); got != tt.want {
			t.Errorf("%s.Format() = %q, want %q", tt.unit, got, tt.want)
		}
	}
}

func TestBucketUnitFormatUsesUTC(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+1800)
	ts := time.Date(2026, time.December, 1, 2, 0, 0, 0, ist) // 2026-11-30 20:30 UTC
	if got := BucketDaily.Format(ts); got != "20261130" {
		t.Errorf("Format() = %q, want 20261130", got)
	}
}

func TestShardFor(t *testing.T) {
	single := DefaultPartitionPolicy()
	if got := single.ShardFor("abc"); got != 0 {
		t.Errorf("single-shard ShardFor = %d, want 0", got)
	}

	p := PartitionPolicy{BucketUnit: BucketHourly, WriteShards: 16}
	seen := make(map[int16]bool)
	for i := 0; i < 1000; i++ {
		slug := string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('0'+i%10))
		shard := p.ShardFor(slug)
		if shard < 0 || shard >= 16 {
			t.Fatalf("ShardFor(%q) = %d, out of range", slug, shard)
		}
		if shard != p.ShardFor(slug) {
			t.Fatalf("ShardFor(%q) is not deterministic", slug)
		}
		seen[shard] = true
	}
	if len(seen) < 12 {
		t.Errorf("only %d of 16 shards used", len(seen))
	}
}

func TestSelectPolicy(t *testing.T) {
	jan := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	jun := time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC)
	policies := []PartitionPolicy{ // newest first
		{EffectiveFrom: jun, BucketUnit: BucketHourly, WriteShards: 16},
		{EffectiveFrom: jan, BucketUnit: BucketDaily, WriteShards: 8},
	}

	tests := []struct {
		name string
		at   time.Time
		want PartitionPolicy
	}{
		{"before first epoch", jan.Add(-time.Second), DefaultPartitionPolicy()},
		{"first epoch start", jan, policies[1]},
		{"inside first epoch", jun.Add(-time.Second), policies[1]},
		{"second epoch start", jun, policies[0]},
		{"after last epoch", jun.AddDate(1, 0, 0), policies[0]},
	}
	for _, tt := range tests {
		if got := selectPolicy(policies, tt.at); got != tt.want {
			t.Errorf("%s: selectPolicy = %+v, want %+v", tt.name, got, tt.want)
		}
	}

	if got := selectPolicy(nil, jun); got != DefaultPartitionPolicy() {
		t.Errorf("no policies: got %+v, want default", got)
	}
}

func TestTTLSeconds(t *testing.T) {
	now := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)

	if got, err := ttlSeconds(now, now.Add(90*time.Second)); err != nil || got != 90 {
		t.Errorf("ttlSeconds = %d, %v; want 90, nil", got, err)
	}
	if _, err := ttlSeconds(now, now); !errors.Is(err, ErrInvalidExpiry) {
		t.Errorf("expiry == now: err = %v, want ErrInvalidExpiry", err)
	}
	if _, err := ttlSeconds(now, now.Add(-time.Hour)); !errors.Is(err, ErrInvalidExpiry) {
		t.Errorf("expiry in the past: err = %v, want ErrInvalidExpiry", err)
	}
	if got, err := ttlSeconds(now, now.AddDate(50, 0, 0)); err != nil || got != maxTTLSeconds {
		t.Errorf("ttlSeconds far future = %d, %v; want %d, nil", got, err, maxTTLSeconds)
	}
}
