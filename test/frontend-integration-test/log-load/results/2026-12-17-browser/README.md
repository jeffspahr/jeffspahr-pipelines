# Rendered Run Details log checks

The candidate is [ce7683c6b](https://github.com/jeffspahr/jeffspahr-pipelines/commit/ce7683c6b),
main e141d3697 plus the #16562 head 5ae267cf8. The [browser harness](../../../../../frontend/browser17.mjs)
runs production Vite assets and the compiled Node UI with
`STREAM_LOGS_FROM_SERVER_API=true` at `/pipeline/`. It clicks the task
then Logs, checks response bytes and visible text, and records API paths
and caller identity. All Run Details graphs use synthetic run, task and
experiment metadata. The executor and initialization driver are separate
cases. This does not cover the System Logs artifact URI path.

## Chrome with controlled API responses

[Local evidence](local.jsonl) shows standalone and multi-user UI sessions.
The harness supplies known API responses to examine UI behavior independently
of the backend. Both sessions displayed executor, driver and imported logs.
HTTP 503 and multi-user HTTP 403 responses showed an error without a second
log request. Leaving Run Details during a stalled request produced
`net::ERR_ABORTED` and closed the API stub's connection within two seconds.
The 403 here checks UI handling only. The configured infrastructure clients
pointed at a local denial responder and made zero requests.

Four concurrent Chrome pages in separate contexts used the same UI process
per mode. The first two refreshed normally. Another received 429 with
Retry-After 15. The fourth went offline for 13.5 seconds after its first
read. Each loaded the next successful response in the rendered log viewer.

| Mode | Normal refreshes | Next request after 429 | Wait after reconnect |
| --- | --- | --- | --- |
| Standalone | 10.35 s, 11.19 s | 22.37 s | 6.77 s |
| Multi-user | 10.77 s, 11.41 s | 20.07 s | 6.53 s |

These measurements cover separate browser clients. The per-client limits of
four active and sixteen pending reads are covered by the [scheduler tests](../../../../../frontend/src/lib/LogReadScheduler.test.ts).
[All 152 focused tests](unit.txt) passed.

Use the Node and npm versions pinned under frontend and a local Chrome install.

```sh
cd frontend
npm ci --no-audit
npm --prefix server run build
npm run build:tailwind
node_modules/.bin/vite build
npm run test:ui -- src/lib/LogReadScheduler.test.ts src/components/tabs/RuntimeNodeDetailsV2.test.tsx src/pages/RunDetailsV2.test.tsx
for mode in standalone multi; do
  node browser17.mjs "$mode"
  TABS=1 node browser17.mjs "$mode"
done
```

The browser checks do not establish a rolling deployment, mid-stream
revocation, broad compatibility with custom containers or supported load.
