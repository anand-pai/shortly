package models

import "time"

// type CompanyUrl struct {
// 	CompanyId string    `db:"company_id"`
// 	Bucket    string    `db:"bucket"`
// 	CreatedAt time.Time `db:"created_at"`
// 	Slug      string    `db:"slug"`
// 	LongUrl   string    `db:"long_url"`
// }

// var companyUrlMeta = table.Metadata{
// 	Name:    "company_urls",
// 	Columns: []string{"company_id", "bucket", "created_at", "slug", "long_url"},
// 	PartKey: []string{"company_id", "bucket"},
// 	SortKey: []string{"created_at", "slug"},
// }

// type UrlMapping struct {
// 	Slug      string    `db:"slug"`
// 	Channel   int       `db:"channel"`
// 	CompanyId string    `db:"company_id"`
// 	CreatedAt time.Time `db:"created_at"`
// 	ExpiresAt time.Time `db:"expires_at"`
// 	LongUrl   string    `db:"long_url"`
// }

// var urlMappingMeta = table.Metadata{
// 	Name:    "url_mapping",
// 	Columns: []string{"slug", "channel", "company_id", "created_at", "expires_at", "long_url"},
// 	PartKey: []string{"slug"},
// 	SortKey: nil,
// }

// var CompanyUrlTable = table.New(companyUrlMeta)
// var UrlMappingTable = table.New(urlMappingMeta)

type ShortUrl struct {
	Slug      string    `json:"slug"`
	Channel   int       `json:"channel"`
	LongUrl   string    `json:"long_url" `
	CompanyId string    `json:"company_id" `
	Callback  string    `json:"callback"`
	Title     string    `json:"title"`
	Domain    string    `json:"domain"`
	Expiry    time.Time `json:"expiry"`
	IsAdvc    int       `json:"is_advc"`
}

type UrlMapping struct {
	Slug      string `json:"slug" db:"slug"`
	Channel   int    `json:"channel" db:"channel"`
	LongUrl   string `json:"long_url" db:"long_url"`
	Domain    string `json:"domain" db:"domain"`
	Title     string `json:"title" db:"title"`
	CompanyId string `json:"company_id" db:"company_id"`
	Advanced  int    `json:"advanced" db:"advanced"`
}

// CompanyUrlCreated is a row of company_urls_created. It is an index only; the
// URL details are read from url_mappings by slug.
type CompanyUrlCreated struct {
	CompanyId     string    `json:"company_id" db:"company_id"`
	CreatedBucket string    `json:"created_bucket" db:"created_bucket"`
	ShardId       int       `json:"shard_id" db:"shard_id"`
	CreatedAt     time.Time `json:"created_at" db:"created_at"`
	Slug          string    `json:"slug" db:"slug"`
}

// CompanyUrlExpiry is a row of company_urls_expiry. It is an index only; the
// URL details are read from url_mappings by slug.
type CompanyUrlExpiry struct {
	CompanyId    string    `json:"company_id" db:"company_id"`
	ExpiryBucket string    `json:"expiry_bucket" db:"expiry_bucket"`
	ShardId      int       `json:"shard_id" db:"shard_id"`
	ExpiryAt     time.Time `json:"expiry_at" db:"expiry_at"`
	Slug         string    `json:"slug" db:"slug"`
}

// CompanyUrlFilter selects the short URLs of one company to list. Created and
// Expiry are closed intervals; at least one must be set, and when both are set a
// URL must match both.
type CompanyUrlFilter struct {
	CompanyId string
	Created   *TimeRange
	Expiry    *TimeRange
	PageSize  int
	PageToken string
}

// TimeRange is the closed interval [From, To].
type TimeRange struct {
	From time.Time
	To   time.Time
}

// CompanyUrl is one listed short URL. CreatedAt and ExpiryAt are exact for the
// filter the listing is ordered by and derived from the row's write time and TTL
// (accurate to about a second) for the other.
type CompanyUrl struct {
	Slug      string
	Channel   int
	LongUrl   string
	CompanyId string
	Title     string
	Domain    string
	Callback  string
	Advanced  int
	CreatedAt time.Time
	ExpiryAt  time.Time
}

type CompanyUrlPage struct {
	Urls          []CompanyUrl
	NextPageToken string
}
