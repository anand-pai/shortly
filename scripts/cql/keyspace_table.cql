-- Txtly schema, per docs/txtly-scylla-partitioning-strategy-poc.md (section 5.1).
-- Fresh install: run this file once.
--
-- Existing cluster whose url_mappings still has created_at / expiry_at, in this order:
--   1. ALTER TABLE txtly.url_mappings ADD title text;          -- before deploying: the new version writes these
--      ALTER TABLE txtly.url_mappings ADD domain text;
--      ALTER TABLE txtly.url_mappings ADD callback text;       -- (skip any column that already exists)
--   2. deploy the new application version
--   3. ALTER TABLE txtly.url_mappings DROP created_at;         -- after no old pod is left: the old
--      ALTER TABLE txtly.url_mappings DROP expiry_at;          -- version still writes these columns
--
-- The keyspace keeps the POC replication factor of 1. Production must use
-- 'dc1': 3 (see the doc); change it here before applying to a production cluster.
CREATE KEYSPACE IF NOT EXISTS txtly WITH replication = {'class': 'NetworkTopologyStrategy'};

-- 1. Redirect hot path: one-row partitions keyed by slug, O(1) lookup.
-- Rows are written with a per-row TTL equal to the time until the link expires.
-- created_at / expiry_at are not stored here: the listing tables hold them as sort keys,
-- and a row's creation and expiry times can be read back with WRITETIME() and TTL().


CREATE TABLE IF NOT EXISTS txtly.url_mappings (
    slug       text,
    long_url   text,
    company_id text,
    title      text,
    domain     text,
    channel    smallint,   -- 0 = SMS (8-char slug), 1 = RCS/WA (11-char slug)
    advanced   smallint,
    callback   text,
    PRIMARY KEY (slug)
) WITH default_time_to_live = 0
  AND caching = {'keys': 'ALL', 'rows_per_partition': 'ALL'}
  AND bloom_filter_fp_chance = 0.01
  AND speculative_retry = '99.0PERCENTILE';
  -- Scylla Enterprise only; add when available:
  --   AND compaction = {'class': 'IncrementalCompactionStrategy'}
  --   AND compression = {'sstable_compression': 'LZ4WithDictsCompressor'}

-- 2. Per-company partitioning policy (tiny table, cached in the app).
-- A company with no row uses Tier S: MONTHLY buckets, 1 write shard.
--   Tier S  MONTHLY x 1    Tier M  DAILY x 1
--   Tier L  DAILY x 8      Tier XL HOURLY x 16
CREATE TABLE IF NOT EXISTS txtly.company_partition_policy (
    company_id     text,
    effective_from timestamp,
    bucket_unit    text,       -- 'MONTHLY' | 'DAILY' | 'HOURLY'
    write_shards   smallint,   -- 1 | 8 | 16 | 32
    PRIMARY KEY (company_id, effective_from)
) WITH CLUSTERING ORDER BY (effective_from DESC)
  AND caching = {'keys': 'ALL', 'rows_per_partition': 'ALL'};

-- 3. Company listing ordered by created time and date range.
-- Index only: it holds slug and the sort key. A listing page reads this table
-- first, then fetches the rows from url_mappings by slug and merges them in the app.
CREATE TABLE IF NOT EXISTS txtly.company_urls_created (
    company_id     text,
    created_bucket text,       -- '202612' | '20261201' | '2026120113' per policy
    shard_id       smallint,   -- 0 .. write_shards-1
    created_at     timestamp,
    slug           text,
    PRIMARY KEY ((company_id, created_bucket, shard_id), created_at, slug)
) WITH CLUSTERING ORDER BY (created_at DESC, slug ASC)
  AND caching = {'keys': 'ALL', 'rows_per_partition': 'NONE'};

-- 4. Company listing ordered by expiry time. Index only, like the table above.
CREATE TABLE IF NOT EXISTS txtly.company_urls_expiry (
    company_id     text,
    expiry_bucket  text,       -- '202706' | '20270601' | '2027060113' per policy
    shard_id       smallint,   -- 0 .. write_shards-1
    expiry_at      timestamp,
    slug           text,
    PRIMARY KEY ((company_id, expiry_bucket, shard_id), expiry_at, slug)
) WITH CLUSTERING ORDER BY (expiry_at DESC, slug ASC)
  AND caching = {'keys': 'ALL', 'rows_per_partition': 'NONE'};
