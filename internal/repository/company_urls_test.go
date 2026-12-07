package repository

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func utc(y int, m time.Month, d, h int) time.Time {
	return time.Date(y, m, d, h, 0, 0, 0, time.UTC)
}

func TestBucketGroupsMonthlyDefault(t *testing.T) {
	from := utc(2026, time.October, 15, 10)
	to := utc(2026, time.December, 5, 12)

	groups, err := bucketGroups(nil, from, to)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		bucket string
		lo, hi time.Time
	}{
		{"202612", utc(2026, time.December, 1, 0), to},
		{"202611", utc(2026, time.November, 1, 0), utc(2026, time.November, 30, 23).Add(59*time.Minute + 59*time.Second + 999*time.Millisecond)},
		{"202610", from, utc(2026, time.October, 31, 23).Add(59*time.Minute + 59*time.Second + 999*time.Millisecond)},
	}
	if len(groups) != len(want) {
		t.Fatalf("got %d groups %+v, want %d", len(groups), groups, len(want))
	}
	for i, w := range want {
		g := groups[i]
		if g.bucket != w.bucket || !g.lo.Equal(w.lo) || !g.hi.Equal(w.hi) || g.shards != 1 {
			t.Errorf("group %d = %+v, want bucket %s [%v, %v]", i, g, w.bucket, w.lo, w.hi)
		}
	}
}

func TestBucketGroupsFollowPolicyEpochs(t *testing.T) {
	// Monthly until 2026-12-03, then daily with 8 shards.
	policies := []PartitionPolicy{
		{EffectiveFrom: utc(2026, time.December, 3, 0), BucketUnit: BucketDaily, WriteShards: 8},
		{EffectiveFrom: utc(2026, time.January, 1, 0), BucketUnit: BucketMonthly, WriteShards: 1},
	}
	from := utc(2026, time.November, 20, 0)
	to := utc(2026, time.December, 4, 12)

	groups, err := bucketGroups(policies, from, to)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range groups {
		got = append(got, g.bucket)
	}
	want := []string{"20261204", "20261203", "202612", "202611"}
	if len(got) != len(want) {
		t.Fatalf("buckets = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("buckets = %v, want %v", got, want)
		}
	}
	if groups[0].shards != 8 || groups[2].shards != 1 {
		t.Errorf("shards = %d, %d; want 8, 1", groups[0].shards, groups[2].shards)
	}
	// The monthly December group stops where the daily epoch starts.
	if wantHi := utc(2026, time.December, 3, 0).Add(-time.Millisecond); !groups[2].hi.Equal(wantHi) {
		t.Errorf("december monthly hi = %v, want %v", groups[2].hi, wantHi)
	}
	// Groups are disjoint and newest first.
	for i := 1; i < len(groups); i++ {
		if !groups[i].hi.Before(groups[i-1].lo) {
			t.Errorf("groups %d and %d overlap or are out of order: %+v %+v", i-1, i, groups[i-1], groups[i])
		}
	}
	if !groups[len(groups)-1].lo.Equal(from) || !groups[0].hi.Equal(to) {
		t.Errorf("groups do not cover [%v, %v]", from, to)
	}
}

func TestBucketGroupsTooWide(t *testing.T) {
	policies := []PartitionPolicy{{BucketUnit: BucketHourly, WriteShards: 16}}
	_, err := bucketGroups(policies, utc(2025, time.January, 1, 0), utc(2026, time.January, 1, 0))
	if !errors.Is(err, ErrRangeTooWide) || !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("err = %v, want ErrRangeTooWide", err)
	}
}

func TestCursorRoundTrip(t *testing.T) {
	e := indexEntry{at: utc(2026, time.December, 5, 12), slug: "abc12345"}
	token := encodeCursor("created", e)

	c, err := decodeCursor("created", token)
	if err != nil {
		t.Fatal(err)
	}
	if !c.time().Equal(e.at) || c.Slug != e.slug {
		t.Errorf("cursor = %+v, want %+v", c, e)
	}

	if c, err := decodeCursor("created", ""); c != nil || err != nil {
		t.Errorf("empty token = %v, %v; want nil, nil", c, err)
	}
	for _, bad := range []string{"%%%", "e30", token} {
		kind := "created"
		if bad == token {
			kind = "expiry"
		}
		if _, err := decodeCursor(kind, bad); !errors.Is(err, ErrInvalidFilter) {
			t.Errorf("decodeCursor(%q, %s) err = %v, want ErrInvalidFilter", bad, kind, err)
		}
	}
}

// url_type is the first clustering column, so Scylla only accepts a time
// restriction when url_type is restricted by equality first.
func TestListCQLRestrictsURLTypeBeforeTime(t *testing.T) {
	for _, idx := range []listIndex{createdIndex, expiryIndex} {
		for name, cql := range map[string]string{"range": idx.rangeCQL(), "tie": idx.tieCQL()} {
			typeAt := strings.Index(cql, "url_type = ?")
			timeAt := strings.Index(cql, idx.timeCol+" ")
			if typeAt < 0 || timeAt < 0 || typeAt > timeAt {
				t.Errorf("%s %s CQL must restrict url_type before %s:%s", idx.kind, name, idx.timeCol, cql)
			}
		}
	}
}

func TestIndexEntryOrder(t *testing.T) {
	a := indexEntry{at: utc(2026, time.December, 2, 0), slug: "b"}
	b := indexEntry{at: utc(2026, time.December, 1, 0), slug: "a"}
	c := indexEntry{at: utc(2026, time.December, 2, 0), slug: "c"}
	if !a.before(b) || b.before(a) {
		t.Error("newer entry must sort first")
	}
	if !a.before(c) || c.before(a) {
		t.Error("same time sorts by slug ascending")
	}
}
