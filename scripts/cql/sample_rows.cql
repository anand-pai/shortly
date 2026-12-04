-- Sample rows for local checks. Run after keyspace_table.cql:
--   cqlsh -f scripts/cql/sample_rows.cql
--
-- Each link is written to url_mappings and to both listing tables, the way the
-- application writes it: the same TTL on every row, and the listing rows keyed by
-- the company's partition policy. Companies with no policy row use Tier S:
-- monthly buckets and shard 0, so created_bucket is '202612' and expiry_bucket is
-- '202706' for the links below.
--
-- Created 2026-12-04 10:15:00 UTC, expiring 180 days later (2027-06-02 10:15:00 UTC).
-- TTL is 15552000 s (180 days). It counts from when you run this file, not from the
-- timestamps above, so the rows expire 180 days after the insert.
-- Re-running the file is safe: the same keys are overwritten.

-- 1. SMS link (channel 0, 8-character slug) with title, domain and callback.
INSERT INTO txtly.url_mappings (slug, long_url, company_id, title, domain, channel, advanced, callback)
VALUES ('aB3kT9xQ', 'https://shop.example.com/offers/winter-sale?utm_source=sms&utm_campaign=wsale26',
        'company-1001', 'Winter Sale 2026', 'sms.example.in', 0, 0,
        'https://api.example.com/hooks/link-clicked')
USING TTL 15552000;
INSERT INTO txtly.company_urls_created (company_id, created_bucket, shard_id, created_at, slug)
VALUES ('company-1001', '202612', 0, '2026-12-04 10:15:00+0000', 'aB3kT9xQ')
USING TTL 15552000;
INSERT INTO txtly.company_urls_expiry (company_id, expiry_bucket, shard_id, expiry_at, slug)
VALUES ('company-1001', '202706', 0, '2027-06-02 10:15:00+0000', 'aB3kT9xQ')
USING TTL 15552000;

-- 2. RCS/WhatsApp link (channel 1, 11-character slug), advanced link.
INSERT INTO txtly.url_mappings (slug, long_url, company_id, title, domain, channel, advanced, callback)
VALUES ('Xy7Qp2LmN8z', 'https://bank.example.com/loans/pre-approved?ref=wa-4821',
        'company-1001', 'Pre-approved Loan Offer', 'wa.example.in', 1, 1,
        'https://api.example.com/hooks/link-clicked')
USING TTL 15552000;
INSERT INTO txtly.company_urls_created (company_id, created_bucket, shard_id, created_at, slug)
VALUES ('company-1001', '202612', 0, '2026-12-04 10:16:30+0000', 'Xy7Qp2LmN8z')
USING TTL 15552000;
INSERT INTO txtly.company_urls_expiry (company_id, expiry_bucket, shard_id, expiry_at, slug)
VALUES ('company-1001', '202706', 0, '2027-06-02 10:16:30+0000', 'Xy7Qp2LmN8z')
USING TTL 15552000;

-- 3. Another company, different domain and callback, no title.
INSERT INTO txtly.url_mappings (slug, long_url, company_id, title, domain, channel, advanced, callback)
VALUES ('mN4wR6vJ', 'https://travel.example.org/bookings/PNR-77120',
        'company-2002', '', 'go.example.org', 0, 0,
        'https://hooks.example.org/txtly/clicks')
USING TTL 15552000;
INSERT INTO txtly.company_urls_created (company_id, created_bucket, shard_id, created_at, slug)
VALUES ('company-2002', '202612', 0, '2026-12-04 10:20:05+0000', 'mN4wR6vJ')
USING TTL 15552000;
INSERT INTO txtly.company_urls_expiry (company_id, expiry_bucket, shard_id, expiry_at, slug)
VALUES ('company-2002', '202706', 0, '2027-06-02 10:20:05+0000', 'mN4wR6vJ')
USING TTL 15552000;

-- Check:
--   SELECT slug, title, domain, callback, TTL(long_url) FROM txtly.url_mappings;
--   SELECT * FROM txtly.company_urls_created
--     WHERE company_id = 'company-1001' AND created_bucket = '202612' AND shard_id = 0;
