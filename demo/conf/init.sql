-- The demo's database: orders and job queues, read by the user metrics.
CREATE TABLE orders (id serial PRIMARY KEY, country text, amount numeric);
INSERT INTO orders (country, amount) SELECT (ARRAY['BG','DE','FR','US'])[1 + i % 4], round((random()*200)::numeric, 2) FROM generate_series(1, 500) i;
CREATE VIEW order_totals AS SELECT country, count(*) AS orders, sum(amount)::float8 AS revenue FROM orders GROUP BY country;
CREATE VIEW job_counts AS SELECT q AS queue, s AS state, floor(random()*50)::int AS jobs
  FROM unnest(ARRAY['mail','invoices']) q, unnest(ARRAY['queued','running','failed']) s;
CREATE ROLE metrics LOGIN;
GRANT SELECT ON orders, order_totals, job_counts TO metrics;
