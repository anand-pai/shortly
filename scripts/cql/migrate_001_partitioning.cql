-- Migrate an existing POC txtly keyspace to the partitioning strategy in
-- docs/txtly-scylla-partitioning-strategy-poc.md.
--
-- Run order:
--   1. This file, BEFORE deploying the new application version.
--   2. Deploy the application. It writes only the new tables.
--
-- The old company_urls_created / company_urls_expiry tables are left in place and
-- no longer written. Their rows are not copied: the new tables use different
-- partition keys and timestamp precision, and the POC data is load-test data.
-- Drop them once nothing reads them (this also frees the data on disk):
--   DROP TABLE IF EXISTS txtly.company_urls_created;
--   DROP TABLE IF EXISTS txtly.company_urls_expiry;

-- url_mappings: add the new columns. Existing rows keep null in them.
ALTER TABLE txtly.url_mappings ADD created_at timestamp;
ALTER TABLE txtly.url_mappings ADD expiry_at timestamp;

ALTER TABLE txtly.url_mappings
    WITH caching = {'keys': 'ALL', 'rows_per_partition': 'ALL'}
    AND bloom_filter_fp_chance = 0.01
    AND speculative_retry = '99.0PERCENTILE';

CREATE TABLE IF NOT EXISTS txtly.company_partition_policy (
    company_id     text,
    effective_from timestamp,
    bucket_unit    text,       -- 'MONTHLY' | 'DAILY' | 'HOURLY'
    write_shards   smallint,   -- 1 | 8 | 16 | 32
    PRIMARY KEY (company_id, effective_from)
) WITH CLUSTERING ORDER BY (effective_from DESC)
  AND caching = {'keys': 'ALL', 'rows_per_partition': 'ALL'};

CREATE TABLE IF NOT EXISTS txtly.company_urls_by_created (
    company_id     text,
    created_bucket text,
    shard_id       smallint,
    created_at     timestamp,
    slug           text,
    expiry_at      timestamp,
    channel        smallint,
    advanced       smallint,
    long_url       text,
    PRIMARY KEY ((company_id, created_bucket, shard_id), created_at, slug)
) WITH CLUSTERING ORDER BY (created_at DESC, slug ASC)
  AND caching = {'keys': 'ALL', 'rows_per_partition': 'NONE'};

CREATE TABLE IF NOT EXISTS txtly.company_urls_by_expiry (
    company_id     text,
    expiry_bucket  text,
    shard_id       smallint,
    expiry_at      timestamp,
    slug           text,
    created_at     timestamp,
    channel        smallint,
    advanced       smallint,
    long_url       text,
    PRIMARY KEY ((company_id, expiry_bucket, shard_id), expiry_at, slug)
) WITH CLUSTERING ORDER BY (expiry_at DESC, slug ASC)
  AND caching = {'keys': 'ALL', 'rows_per_partition': 'NONE'};
