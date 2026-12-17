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

Five concurrent Chrome pages in separate contexts used the same UI process
per mode. The first two refreshed normally. Another received 429 with
Retry-After 15. The fourth went offline for 13.5 seconds after its first
read. The fifth waited 13.5 seconds for the initial response. Its next read
started 10.03 seconds after that response in standalone and 10.50 seconds
after it in multi-user. No refresh overlapped the previous read. All four
successful initial responses grew from 4 KiB to 8 KiB on refresh. The
rate-limited page recovered with 4 KiB. Chrome verified the new text.

Switching tasks during a stalled request closed the old API connection and
displayed the second task's log in both modes.

| Mode | Normal refreshes | Next request after 429 | Wait after reconnect |
| --- | --- | --- | --- |
| Standalone | 11.44 s, 11.72 s | 21.02 s | 7.04 s |
| Multi-user | 11.35 s, 11.80 s | 20.90 s | 9.02 s |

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
  SWITCH=1 node browser17.mjs "$mode"
  TABS=1 node browser17.mjs "$mode"
done
```

The browser checks do not establish a rolling deployment, mid-stream
revocation, broad compatibility with custom containers or supported load.

## Chrome with the KFP API and isolated Node server

The [fork run](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50153812411)
built the candidate and the [fixture](../../../../../.github/workflows/log-browser-dec17.yml)
on Ubuntu. It used kind, MariaDB and SeaweedFS. The Node UI ran in a network
namespace with loopback only and socket bridges for browser and API traffic.
Each browser case verified one log request at the API shim, the expected
run, Pod and caller identity, and no off-origin browser requests. The UI
recorded no direct infrastructure calls.

| Run Details case | Standalone | Multi-user |
| --- | --- | --- |
| Live executor and driver | 4 KiB and 256 KiB | 4 KiB and 256 KiB |
| Imported run while a same-name Pod exists | 4 KiB archived | 4 KiB archived |
| Native executor and driver after Pod deletion | 4 KiB and 256 KiB archived | 4 KiB and 256 KiB archived |
| Tenant B reads tenant A | No tenant isolation expected | API returned 403, UI showed an error |
| Injected 503 | Error shown | Error shown |
| Navigation during injected stall | Request aborted | Request aborted |

For successful cases Chrome compared the full response bytes and checked a
source-specific marker in the rendered viewer. The shim forwarded log
requests to the API except for the injected stall and 503. It supplied
synthetic metadata throughout. The caller header came from the test client.
This leaves ingress identity propagation and metadata retrieval out of scope.

The [first run](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50153399577)
returned 404 after Pod deletion in standalone. The fixture had populated
only scoped keys. Native standalone fallback uses the workflow archive
prefix, while imported and multi-user reads use the scoped template.
The [fixture correction](https://github.com/jeffspahr/jeffspahr-pipelines/commit/491db6a0f)
set the standalone prefix to `artifacts` and seeded the corresponding objects.
No application code changed.

The [raw results](gates.jsonl) include separate HTTP probes before the
browser checks. Both modes switched from direct reads to the isolated API
path and back using fresh UI processes. With 16 standalone follows or four
per multi-user caller, the excess follow received 429 and existing finite
reads still worked. After cancellation, a one-second pause, refilling and
a finite read, the probes recorded 2.43 s standalone and 1.11 s multi-user.
These timings include the pause and subsequent work.
