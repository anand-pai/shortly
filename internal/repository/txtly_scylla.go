package repository

import (
	"context"
	"errors"
	"fmt"
	"shortly/helpers"
	"shortly/models"
	"time"

	"github.com/gocql/gocql"
)

const defaultUrlMappingTable = "url_mappings"
const defaultCompanyUrlsCreatedTable = "company_urls_created"
const defaultCompanyUrlsExpiryTable = "company_urls_expiry"

// Scylla rejects a TTL above 20 years.
const maxTTLSeconds = 630720000

var ErrSlugNotFound = errors.New("slug mapping not found")
var ErrInvalidExpiry = errors.New("expiry must be in the future")

type ScyllaTxtlyRepository struct {
	session  *gocql.Session
	policies *policyResolver
}

func NewScyllaTxtlyRepository(session *gocql.Session) *ScyllaTxtlyRepository {
	return &ScyllaTxtlyRepository{
		session:  session,
		policies: newPolicyResolver(session),
	}
}

// Every insert carries USING TTL so Scylla expires the row at expiry_at without
// writing a delete tombstone.

func (r *ScyllaTxtlyRepository) insertURLMappingCQL() string {
	return fmt.Sprintf(`
		INSERT INTO %s (
			slug,
			long_url,
			channel,
			company_id,
			advanced,
			title,
			domain,
			callback,
			type
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		USING TTL ?
	`, defaultUrlMappingTable)
}

func (r *ScyllaTxtlyRepository) insertCompanyUrlsCreatedCQL() string {
	return fmt.Sprintf(`
		INSERT INTO %s (
			company_id,
			created_bucket,
			shard_id,
			created_at,
			slug,
			url_type
		) VALUES (?, ?, ?, ?, ?, ?)
		USING TTL ?
	`, defaultCompanyUrlsCreatedTable)
}

func (r *ScyllaTxtlyRepository) insertCompanyUrlsExpiryCQL() string {
	return fmt.Sprintf(`
		INSERT INTO %s (
			company_id,
			expiry_bucket,
			shard_id,
			expiry_at,
			slug,
			url_type
		) VALUES (?, ?, ?, ?, ?, ?)
		USING TTL ?
	`, defaultCompanyUrlsExpiryTable)
}

func (r *ScyllaTxtlyRepository) getBySlug() string {
	return fmt.Sprintf(`
		SELECT slug, long_url, company_id, channel, advanced
		FROM %s
		WHERE slug = ?
	`, defaultUrlMappingTable)
}

// ttlSeconds is the lifetime of a row written at now that must expire at expiry.
func ttlSeconds(now, expiry time.Time) (int, error) {
	ttl := int64(expiry.Sub(now) / time.Second)
	if ttl <= 0 {
		return 0, ErrInvalidExpiry
	}
	if ttl > maxTTLSeconds {
		ttl = maxTTLSeconds
	}
	return int(ttl), nil
}

func (r *ScyllaTxtlyRepository) CreateShortURL(ctx context.Context, shortUrl models.ShortUrl) (models.ShortUrl, error) {

	if shortUrl.CompanyId == "" {
		return models.ShortUrl{}, fmt.Errorf("company_id not present")
	}

	now := time.Now().UTC()

	// created is the write time. It is not stored on url_mappings; it is the
	// sort key of company_urls_created.
	created := now

	if shortUrl.Expiry.IsZero() {
		shortUrl.Expiry = now.AddDate(0, 6, 0)
	}

	ttl, err := ttlSeconds(now, shortUrl.Expiry)
	if err != nil {
		return models.ShortUrl{}, err
	}

	// Each listing table resolves the company's policy epoch at the timestamp it
	// is keyed by, so a tier change never moves rows that are already written.
	policies := r.policies.Policies(ctx, shortUrl.CompanyId)
	createdPolicy := selectPolicy(policies, created)
	expiryPolicy := selectPolicy(policies, shortUrl.Expiry)

	createdBucket := createdPolicy.BucketUnit.Format(created)
	createdShard := createdPolicy.ShardFor(shortUrl.Slug)
	expiryBucket := expiryPolicy.BucketUnit.Format(shortUrl.Expiry)
	expiryShard := expiryPolicy.ShardFor(shortUrl.Slug)

	var batch *gocql.Batch

	batchMode := helpers.GetEnv("GOCQL_LOGGED_BATCH_MODE")
	if batchMode == "1" {
		batch = r.session.Batch(gocql.LoggedBatch) // overhead
	} else {
		batch = r.session.Batch(gocql.UnloggedBatch)
	}

	batch = batch.WithContext(ctx)

	// url_type 0 for SMS and RCS/WA, 1 for every other channel. The listing
	// reader walks exactly the values in listURLTypes.
	urlType := 0
	if shortUrl.Channel != 0 && shortUrl.Channel != 1 {
		urlType = 1
	}

	batch.Query(r.insertURLMappingCQL(),
		shortUrl.Slug, shortUrl.LongUrl, shortUrl.Channel, shortUrl.CompanyId, shortUrl.IsAdvc,
		shortUrl.Title, shortUrl.Domain, shortUrl.Callback, urlType, ttl)
	batch.Query(r.insertCompanyUrlsCreatedCQL(),
		shortUrl.CompanyId, createdBucket, createdShard, created, shortUrl.Slug, urlType, ttl)
	batch.Query(r.insertCompanyUrlsExpiryCQL(),
		shortUrl.CompanyId, expiryBucket, expiryShard, shortUrl.Expiry, shortUrl.Slug, urlType, ttl)

	// Each statement is an INSERT with fixed values, so running the batch again
	// after a timeout writes the same rows. Mark them idempotent so gocql may retry.
	for i := range batch.Entries {
		batch.Entries[i].Idempotent = true
	}

	if err := r.session.ExecuteBatch(batch); err != nil {
		return models.ShortUrl{}, fmt.Errorf("insert cql error : %w", err)
	}

	// event publish created

	return shortUrl, nil

}

func (r *ScyllaTxtlyRepository) GetShortURL(ctx context.Context, slug string) (models.UrlMapping, error) {
	urlMapping := models.UrlMapping{}
	err := r.session.Query(r.getBySlug(), slug).WithContext(ctx).Scan(
		&urlMapping.Slug,
		&urlMapping.LongUrl,
		&urlMapping.CompanyId,
		&urlMapping.Channel,
		&urlMapping.Advanced,
	)
	if err != nil {
		if errors.Is(err, gocql.ErrNotFound) {
			return models.UrlMapping{}, ErrSlugNotFound
		}
		return models.UrlMapping{}, err
	}

	return urlMapping, nil
}
