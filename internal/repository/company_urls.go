package repository

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"shortly/models"
	"sort"
	"sync"
	"time"

	"github.com/gocql/gocql"
)

const (
	defaultListPageSize = 50
	maxListPageSize     = 100

	// A range is split into one group per time bucket. This bounds the number of
	// buckets a single request may walk, so an hourly company cannot be asked to
	// scan years of empty partitions.
	maxListBuckets = 1000

	// Entries read from an index in one request, including those dropped by the
	// second filter. When it is reached the page is returned short with a token.
	maxListScan = 5000

	mappingFetchConcurrency = 16
)

var (
	// ErrInvalidFilter is wrapped by every error caused by the caller's filter or page token.
	ErrInvalidFilter = errors.New("invalid filter")
	ErrRangeTooWide  = fmt.Errorf("%w: time range spans too many partitions, narrow the range", ErrInvalidFilter)
)

// listURLTypes are the url_type values stored in the listing tables. url_type is
// the first clustering column, so a time range can only be read inside one
// url_type. Every type is read separately and the results are merged in the app.
// Add a value here whenever the writer starts storing a new url_type.
var listURLTypes = []int16{0, 1}

// listIndex describes one of the two listing tables. Both have the same shape:
// ((company_id, <bucket>, shard_id), url_type, <time>, slug).
type listIndex struct {
	kind      string
	table     string
	bucketCol string
	timeCol   string
}

var (
	createdIndex = listIndex{kind: "created", table: defaultCompanyUrlsCreatedTable, bucketCol: "created_bucket", timeCol: "created_at"}
	expiryIndex  = listIndex{kind: "expiry", table: defaultCompanyUrlsExpiryTable, bucketCol: "expiry_bucket", timeCol: "expiry_at"}
)

func (i listIndex) rangeCQL() string {
	return fmt.Sprintf(`
		SELECT %[1]s, slug FROM %[2]s
		WHERE company_id = ? AND %[3]s = ? AND shard_id = ? AND url_type = ? AND %[1]s >= ? AND %[1]s < ?
		LIMIT ?
	`, i.timeCol, i.table, i.bucketCol)
}

// tieCQL reads the rows that share the cursor's time and sort after its slug.
func (i listIndex) tieCQL() string {
	return fmt.Sprintf(`
		SELECT %[1]s, slug FROM %[2]s
		WHERE company_id = ? AND %[3]s = ? AND shard_id = ? AND url_type = ? AND %[1]s = ? AND slug > ?
		LIMIT ?
	`, i.timeCol, i.table, i.bucketCol)
}

func (r *ScyllaTxtlyRepository) getListMappingCQL() string {
	return fmt.Sprintf(`
		SELECT slug, long_url, company_id, channel, advanced, title, domain, callback, TTL(long_url), WRITETIME(long_url)
		FROM %s
		WHERE slug = ?
	`, defaultUrlMappingTable)
}

// indexEntry is a row of a listing table. The listing order is at DESC, slug ASC.
type indexEntry struct {
	at   time.Time
	slug string
}

func (e indexEntry) before(o indexEntry) bool {
	if !e.at.Equal(o.at) {
		return e.at.After(o.at)
	}
	return e.slug < o.slug
}

// bucketGroup is the closed time interval [lo, hi] stored in one bucket, read
// from shards 0..shards-1.
type bucketGroup struct {
	bucket string
	shards int
	lo, hi time.Time
}

type listCursor struct {
	Kind string `json:"k"`
	Unix int64  `json:"t"` // milliseconds
	Slug string `json:"s"`
}

func (c listCursor) time() time.Time { return time.UnixMilli(c.Unix).UTC() }

func encodeCursor(kind string, e indexEntry) string {
	b, _ := json.Marshal(listCursor{Kind: kind, Unix: e.at.UnixMilli(), Slug: e.slug})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(kind, token string) (*listCursor, error) {
	if token == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, fmt.Errorf("%w: page_token is malformed", ErrInvalidFilter)
	}
	var c listCursor
	if err := json.Unmarshal(raw, &c); err != nil || c.Slug == "" || c.Kind != kind {
		return nil, fmt.Errorf("%w: page_token is malformed or belongs to a different filter", ErrInvalidFilter)
	}
	return &c, nil
}

func bucketStart(u BucketUnit, t time.Time) time.Time {
	t = t.UTC()
	switch u {
	case BucketDaily:
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	case BucketHourly:
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, time.UTC)
	default:
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
}

// bucketGroups splits [from, to] into the buckets written under the company's
// policy epochs, newest first. A bucket is keyed by the policy in force at the
// row's own timestamp, which is how CreateShortURL wrote it. Groups are disjoint
// in time and together cover the range.
func bucketGroups(policies []PartitionPolicy, from, to time.Time) ([]bucketGroup, error) {
	const step = time.Millisecond

	var groups []bucketGroup
	cur := to
	for !cur.Before(from) {
		p := selectPolicy(policies, cur)
		segLo := from
		if eff := p.EffectiveFrom.Truncate(step); eff.After(segLo) {
			segLo = eff
		}
		for {
			start := bucketStart(p.BucketUnit, cur)
			lo := start
			if lo.Before(segLo) {
				lo = segLo
			}
			groups = append(groups, bucketGroup{bucket: p.BucketUnit.Format(cur), shards: p.WriteShards, lo: lo, hi: cur})
			if len(groups) > maxListBuckets {
				return nil, ErrRangeTooWide
			}
			if !start.After(segLo) {
				break
			}
			cur = start.Add(-step)
		}
		cur = segLo.Add(-step)
	}
	return groups, nil
}

func (r *ScyllaTxtlyRepository) scanEntries(ctx context.Context, cql string, args ...any) ([]indexEntry, error) {
	iter := r.session.Query(cql, args...).WithContext(ctx).Iter()
	var (
		out []indexEntry
		e   indexEntry
	)
	for iter.Scan(&e.at, &e.slug) {
		e.at = e.at.UTC()
		out = append(out, e)
	}
	if err := iter.Close(); err != nil {
		return nil, err
	}
	return out, nil
}

// readShard returns up to limit entries of one partition and url_type inside g
// that sort after cur, in listing order.
func (r *ScyllaTxtlyRepository) readShard(ctx context.Context, idx listIndex, companyID string, g bucketGroup, shard int, urlType int16, cur *listCursor, limit int) ([]indexEntry, error) {
	var out []indexEntry
	hiExcl := g.hi.Add(time.Millisecond)

	if cur != nil && !cur.time().After(g.hi) {
		// The cursor falls inside this group: finish its timestamp, then go older.
		c := cur.time()
		ties, err := r.scanEntries(ctx, idx.tieCQL(), companyID, g.bucket, int16(shard), urlType, c, cur.Slug, limit)
		if err != nil {
			return nil, err
		}
		out = ties
		hiExcl = c
	}

	if hiExcl.After(g.lo) && len(out) < limit {
		rows, err := r.scanEntries(ctx, idx.rangeCQL(), companyID, g.bucket, int16(shard), urlType, g.lo, hiExcl, limit-len(out))
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// readGroup merges the shards and url_types of one bucket.
func (r *ScyllaTxtlyRepository) readGroup(ctx context.Context, idx listIndex, companyID string, g bucketGroup, cur *listCursor, limit int) ([]indexEntry, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		all      []indexEntry
		firstErr error
	)
	for shard := 0; shard < g.shards; shard++ {
		for _, urlType := range listURLTypes {
			wg.Add(1)
			go func(shard int, urlType int16) {
				defer wg.Done()
				rows, err := r.readShard(ctx, idx, companyID, g, shard, urlType, cur, limit)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					if firstErr == nil {
						firstErr = err
						cancel()
					}
					return
				}
				all = append(all, rows...)
			}(shard, urlType)
		}
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}

	sort.Slice(all, func(i, j int) bool { return all[i].before(all[j]) })
	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// readIndex returns up to n entries after cur, walking the groups newest first.
// Fewer than n means the index is exhausted.
func (r *ScyllaTxtlyRepository) readIndex(ctx context.Context, idx listIndex, companyID string, groups []bucketGroup, cur *listCursor, n int) ([]indexEntry, error) {
	var out []indexEntry
	for _, g := range groups {
		if cur != nil && cur.time().Before(g.lo) {
			continue // entirely newer than the cursor
		}
		rows, err := r.readGroup(ctx, idx, companyID, g, cur, n-len(out))
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if len(out) >= n {
			break
		}
	}
	return out, nil
}

// hydrate loads the URL of each entry from url_mappings. The result is aligned
// with entries; an element is nil when the URL expired since it was indexed or
// belongs to another company.
func (r *ScyllaTxtlyRepository) hydrate(ctx context.Context, idx listIndex, companyID string, entries []indexEntry) ([]*models.CompanyUrl, error) {
	out := make([]*models.CompanyUrl, len(entries))
	errs := make([]error, len(entries))
	now := time.Now().UTC()

	sem := make(chan struct{}, mappingFetchConcurrency)
	var wg sync.WaitGroup
	for i := range entries {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()

			var (
				u         models.CompanyUrl
				ttl       int
				writeTime int64
			)
			err := r.session.Query(r.getListMappingCQL(), entries[i].slug).WithContext(ctx).Scan(
				&u.Slug, &u.LongUrl, &u.CompanyId, &u.Channel, &u.Advanced,
				&u.Title, &u.Domain, &u.Callback, &ttl, &writeTime,
			)
			if err != nil {
				if !isNotFound(err) {
					errs[i] = err
				}
				return
			}
			if u.CompanyId != companyID || ttl <= 0 {
				return
			}

			derivedCreated := time.UnixMicro(writeTime).UTC()
			derivedExpiry := now.Add(time.Duration(ttl) * time.Second)
			if idx.kind == createdIndex.kind {
				u.CreatedAt, u.ExpiryAt = entries[i].at, derivedExpiry
			} else {
				u.CreatedAt, u.ExpiryAt = derivedCreated, entries[i].at
			}
			out[i] = &u
		}(i)
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func isNotFound(err error) bool { return errors.Is(err, gocql.ErrNotFound) }

func inRange(t time.Time, rg *models.TimeRange) bool {
	return rg == nil || (!t.Before(rg.From) && !t.After(rg.To))
}

func normalizeRange(name string, rg *models.TimeRange) (*models.TimeRange, error) {
	if rg == nil {
		return nil, nil
	}
	if rg.From.IsZero() || rg.To.IsZero() {
		return nil, fmt.Errorf("%w: %s needs both from and to", ErrInvalidFilter, name)
	}
	// Scylla timestamps have millisecond precision.
	out := &models.TimeRange{From: rg.From.UTC().Truncate(time.Millisecond), To: rg.To.UTC().Truncate(time.Millisecond)}
	if out.From.After(out.To) {
		return nil, fmt.Errorf("%w: %s.from is after %s.to", ErrInvalidFilter, name, name)
	}
	return out, nil
}

// ListCompanyURLs lists a company's short URLs whose created and/or expiry time
// falls inside the filter, newest first by the driving time: created when a
// created range is given, otherwise expiry. When both ranges are given the
// created index is read and the expiry range is applied to the expiry derived
// from the row's TTL, which is accurate to about a second.
func (r *ScyllaTxtlyRepository) ListCompanyURLs(ctx context.Context, f models.CompanyUrlFilter) (models.CompanyUrlPage, error) {
	if f.CompanyId == "" {
		return models.CompanyUrlPage{}, fmt.Errorf("%w: company_id not present", ErrInvalidFilter)
	}
	created, err := normalizeRange("created", f.Created)
	if err != nil {
		return models.CompanyUrlPage{}, err
	}
	expiry, err := normalizeRange("expiry", f.Expiry)
	if err != nil {
		return models.CompanyUrlPage{}, err
	}
	if created == nil && expiry == nil {
		return models.CompanyUrlPage{}, fmt.Errorf("%w: set a created or expiry range", ErrInvalidFilter)
	}

	pageSize := f.PageSize
	switch {
	case pageSize < 0:
		return models.CompanyUrlPage{}, fmt.Errorf("%w: page_size is negative", ErrInvalidFilter)
	case pageSize == 0:
		pageSize = defaultListPageSize
	case pageSize > maxListPageSize:
		pageSize = maxListPageSize
	}

	idx, driver, other := createdIndex, created, expiry
	if created == nil {
		idx, driver, other = expiryIndex, expiry, nil
	}

	cur, err := decodeCursor(idx.kind, f.PageToken)
	if err != nil {
		return models.CompanyUrlPage{}, err
	}

	policies := r.policies.Policies(ctx, f.CompanyId)
	groups, err := bucketGroups(policies, driver.From, driver.To)
	if err != nil {
		return models.CompanyUrlPage{}, err
	}

	want := pageSize + 1
	var (
		urls     []models.CompanyUrl
		kept     []indexEntry
		scanned  int
		lastSeen indexEntry
		cutShort bool
	)

	for len(urls) < want {
		entries, err := r.readIndex(ctx, idx, f.CompanyId, groups, cur, want)
		if err != nil {
			return models.CompanyUrlPage{}, fmt.Errorf("read %s index: %w", idx.table, err)
		}
		if len(entries) == 0 {
			break
		}
		rows, err := r.hydrate(ctx, idx, f.CompanyId, entries)
		if err != nil {
			return models.CompanyUrlPage{}, fmt.Errorf("read url mappings: %w", err)
		}
		for i, u := range rows {
			if u == nil || !inRange(u.ExpiryAt, other) {
				continue
			}
			urls = append(urls, *u)
			kept = append(kept, entries[i])
			if len(urls) == want {
				break
			}
		}

		lastSeen = entries[len(entries)-1]
		scanned += len(entries)
		if len(entries) < want {
			break // index exhausted
		}
		if len(urls) < want && scanned >= maxListScan {
			cutShort = true
			break
		}
		cur = &listCursor{Kind: idx.kind, Unix: lastSeen.at.UnixMilli(), Slug: lastSeen.slug}
	}

	page := models.CompanyUrlPage{}
	switch {
	case len(urls) > pageSize:
		page.Urls = urls[:pageSize]
		page.NextPageToken = encodeCursor(idx.kind, kept[pageSize-1])
	case cutShort:
		page.Urls = urls
		page.NextPageToken = encodeCursor(idx.kind, lastSeen)
	default:
		page.Urls = urls
	}
	return page, nil
}
