# Demo

The demo shows the web pages of the exporter and the Target Allocator with
synthetic data, at <https://pue.interesting.services>. Visitors can open
every page of one Target Allocator and two exporters, probe each collector
and run the debug page. The demo cannot change anything, and it makes no
request to anything outside itself.

The demo runs on Cloudflare Workers, on the free plan.

## How the demo works

The demo is a recording. It has no backend.

```text
  CI (demo.yml)                                   Cloudflare
  ┌──────────────────────────────────────┐        ┌───────────────────────────┐
  │ fake backends (demo/feed), Postgres  │        │ Worker (demo/src)         │
  │   ▲                                  │ deploy │   demo page, top bar,     │
  │ allocator + 2 exporters (demo/conf)  │ ─────► │   recorded pages with     │
  │   ▲                                  │        │   their times moved to now│
  │ recorder (demo/record/record.ts)     │        │ recorded files (dist/snap)│
  └──────────────────────────────────────┘        └───────────────────────────┘
```

1. CI builds the exporter and the Target Allocator of the commit
   (`demo/build.sh`), with the `discovery_rules` feature, and starts them
   (`demo/start.sh`): one allocator and two exporters, members
   `exporter-1` and `exporter-2`, with OTLP export of metrics, logs and
   traces on. Everything listens on 127.0.0.1 of the runner.
2. The exporters scrape fake backends (`demo/feed`), each through a
   collector that shows a kind of parsing ([The collectors](#the-collectors)).
   A Postgres service container has the orders and job queues of
   `demo/conf/init.sql`. The allocator finds targets in static targets,
   file service discovery, HTTP service discovery, Kubernetes EndpointSlices
   and annotated pods, and shares them between the two exporters. The values
   move in waves, so the pages change.
3. The recorder waits until the pages have scrapes to show. Then it opens
   the exporters' pages in a headless browser (the runner's Chrome, so
   there is no browser download) and clicks what only reads or calculates:
   **Probe** and **Debug** of each collector, **Run** on the debug page for
   the playground and each collector's first static target, and the OTLP
   endpoint tests. It records each request the pages send and its answer.
4. The recorder follows every link of the three instances' pages and gets
   each page 12 times, one time each 5 seconds (a frame). A page that
   refreshes itself also gets its fragment (`?format=fragment`), which its
   script asks for. It replaces the times in the answers with tokens
   relative to the moment of each answer, and the instances' addresses with
   the demo's paths (`demo/src/snapshot.ts`).
5. The recorder writes the answers and `snap/manifest.json`: the request
   keys and the answer files of each key.
6. CI checks the recording (`demo/record/check.ts`) and deploys the Worker
   and the files with `wrangler deploy`.

The demo uses the pages of the instances without changes. The `demo/`
folder has only the demo parts.

## The collectors

The collectors are in `demo/conf/config.yaml`, their targets in
`demo/conf/static-targets.yaml`.

| Collector | Source | What it shows |
|---|---|---|
| `shop_json` | Each region's shop statistics, JSON | jq with items, a funnel by step, durations (`"42ms"`) and a time read with `parse_duration` and `parse_time`. One shop always answers 503, one answers after a second, so its scrapes become traces. |
| `inventory_csv` | The warehouses' stock, CSV | Derived series: free stock (`difference`) and stock by region (`sum` by labels). |
| `payments_xml` | A payment gateway's status, XML with namespaces | XPath with `count()` and `sum()`, a `value_map` for states, a time format, a derived decline ratio. |
| `status_html` | A public status page, HTML | CSS selectors over table rows, a `value_map` and a `scale`. |
| `warehouse_telemetry` | Warehouse sensors, InfluxDB line protocol | Measurements, tags and typed fields selected with jq. |
| `checkout_log` | An API's access log, NDJSON | A histogram of request durations by route, and counts grouped by route and status. |
| `session_cache` | A memcached-like `stats` answer, TCP | Regex over `STAT` lines, derived hit and memory ratios. |
| `stock_forecast` | The shop statistics again | A Python script with state: orders a second since the last scrape, and the hours each product's stock lasts at that pace. |
| `node_metrics` | Nodes found by discovery, Prometheus text | Metrics passed through, with a histogram. |
| `pg_jobs`, `pg_orders` | Postgres | SQL with arguments, counters by region and country. |
| `k8s_deployments` | The fake Kubernetes API | The Deployments of the `shop` namespace. |

### The data agrees with itself

The fake backends and Postgres compute their values from one clock that
starts on 2026-12-01 (`demo/feed/world.go`, `world_seconds()` in
`init.sql`), so the sources tell one story:

- A region's orders are the sum of its countries' orders, in the shop's
  JSON and in Postgres alike, and its revenue is orders times its basket.
- A shop's stock of a product is the sum of the quantities in its region's
  warehouses in the inventory CSV.
- The payment gateway's transactions are shares of all regions' orders, and
  its declines a share of those.
- When the `wallet` provider is degraded on the gateway, it is degraded on
  the status page too, and the checkout log's payments are slower and fail
  more often.
- The cache's hits grow with the orders, and each Deployment's replicas
  match its pods.

## Requests to the outside

Nothing in the demo can reach outside the runner or the Worker:

- Every collector may reach only 127.0.0.0/8: `defaults.request.allowed_targets`
  in `demo/conf/config.yaml`.
- The recorder and the check abort every browser request that is not to the
  instances or the local check server, and fail when there was one.
- The Worker makes no request (its tests check that it never calls `fetch`),
  and the pages' Content-Security-Policy allows connections to the demo's
  own origin only.

## The Worker

Every request goes to the Worker (`demo/src/handler.ts`).

| Request | Answer |
|---|---|
| `/` | The demo's page: the demo bar ("Shows a recording of synthetic data. Changes are not possible here."), a top bar that switches between **Target Allocator**, **Exporter 1** and **Exporter 2**, and the page of the instance chosen, embedded below. The address's fragment names that page, such as `#/exporter-1/collectors`, so a link or a reload opens it again. Each instance keeps the last page opened in it. |
| `/allocator/...`, `/exporter-1/...`, `/exporter-2/...` that is in the recording | The recorded answer of the frame that plays now, with its times moved to now, so the data looks live. The frames play in a loop of 60 seconds. `?refresh=` is ignored, as only the page's script uses it. An HTML page gets the frame script (`demo/src/frame.ts`). |
| A `GET` that is not in the recording | 404, with a page that says so. |
| A `POST`, `PUT` or `DELETE` that is not in the recording | 403 with the header `X-Demo-Refused`. The page shows the notice "Not available in the demo" for 5 seconds. A probe or a run that the visitor changed is such a request. |
| A body over 64 KiB | 413. |
| Other methods | 405. |

The frame script fills the target of each probe form with the one the
recording probed, so **Probe** shows a recorded answer at once. It refuses
forms that would post, and it opens the links that leave the demo, such as
the documentation, in a new tab.

## Security and cost

- The demo has no backend, no storage and no secrets. A visitor can only get
  the recorded files, through the Worker.
- The data is synthetic. The fake backends, the Kubernetes API server and
  Postgres run only in CI, during the recording, on 127.0.0.1 of the runner.
  The deployed demo has only the recorded answers.
- The demo's page may embed the instances' pages, and nothing may embed the
  demo: `X-Frame-Options` and `frame-ancestors`. Every answer has a strict
  Content-Security-Policy (the pages' own, with the frame script of the
  demo's origin), HSTS, `nosniff`, `no-referrer` and the cross-origin
  isolation headers. The Worker removes `Set-Cookie`.
- The Cloudflare account is on the Workers free plan, which cannot charge.
  It has a limit of 100,000 Worker requests a day; past it, the demo stops
  answering until the next day. A rate limiting rule of the zone (Security,
  Security rules, "Demo request flood guard") blocks for 10 seconds an IP
  that sends more than 100 requests in 10 seconds, so one visitor cannot use
  the day's requests.

## Deploy

### One-time setup

1. In the Cloudflare dashboard, create an API token from the template
   **Edit Cloudflare Workers**, with **Account resources** set to the
   account and **Zone resources** to the zone of the demo's domain.
2. Add the token and the account ID as secrets of the GitHub repository:

   ```bash
   gh secret set CLOUDFLARE_API_TOKEN
   gh secret set CLOUDFLARE_ACCOUNT_ID
   ```

The Worker's name, the domain and the route are in `demo/wrangler.jsonc`.
The first deploy makes the DNS record and the certificate of the custom
domain.

### Deploy a new recording

Push a tag `demo-*`, or start the `demo` workflow by hand:

```bash
git tag demo-2026-12-20 && git push origin demo-2026-12-20
```

The workflow records the tagged commit, or the branch of a manual run, and
deploys it. A deploy makes a new version of the Worker. Cloudflare moves all
traffic to it at one time, so there is no downtime.

A pull request that changes `demo/` records a short demo, checks it and
builds the Worker. It does not deploy.

## Run the demo on your computer

The start script puts the fake cluster's service account where Kubernetes
mounts it, `/var/run/secrets/kubernetes.io/serviceaccount`, which takes
`sudo`; on macOS, run it in a Linux container or VM. Postgres must answer
on 127.0.0.1:55432 with `demo/conf/init.sql` loaded.

```bash
docker run -d --name pue-demo-postgres -p 127.0.0.1:55432:5432 \
  -e POSTGRES_HOST_AUTH_METHOD=trust -e POSTGRES_DB=app \
  -v "$PWD/demo/conf/init.sql:/docker-entrypoint-initdb.d/init.sql:ro" postgres:17-alpine
BIN=/tmp/pue-demo-bin sh demo/build.sh
BIN=/tmp/pue-demo-bin sh demo/start.sh
cd demo && PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 npm ci
WARMUP_S=20 FRAMES=3 npm run record
SERVE=1 npm run check
```

Then open <http://127.0.0.1:8788>. `npm run check` without `SERVE=1` checks
the recording instead: it opens every recorded page and fails when one asks
for an answer that is not recorded, shows the demo notice without a click,
or has a script error. With `SHOTS=<folder>`, it also takes screenshots at a
desktop's and a phone's size.

## Change the demo

- Data: `demo/feed` (the fake backends), `demo/conf` (the collectors,
  targets, discovery and probe jobs) and `demo/conf/init.sql`.
- What the recorder clicks: `demo/record/record.ts`. Add a click only when
  it does not change anything. The probe targets are `PROBE_TARGETS` in
  `demo/src/frame.ts`.
- The demo's page and its top bar: `demo/src/shell.ts`.

Run the Worker's tests with `npm test` in `demo/` (coverage at least 80%).
