# Sustained archive reads with simulated storage latency

[Eight fork jobs](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50092805116)
at `0c1c15587`. Each runs a fresh K3s cluster, MariaDB, SeaweedFS, a
separate storage relay, the KFP API and the UI. The UI uses API streaming.
There is one runner per deployment, parser and network setting. CPU and
placement vary across hosts. These are independent observations.

## Method

* Compare baseline API parsing (`main`) with [structured parsing](../2026-12-17-structured/README.md)
  (`structured`, including buffered writes and plain text detection).
  The API has two CPUs and a 1 GiB memory limit. The UI and load generator
  run in distinct host processes on two other CPUs.
* Both arms route S3 requests through [a separate proxy](../../relay.go)
  on the API Pod's loopback interface. Local forwards immediately. Delayed
  waits 120 ms per GET before forwarding and paces each response at
  32 MiB/s, independently. The cap applies to stored bytes. A raw object
  is about 10.4 MiB and compressed objects are about 115 KiB. All three
  decode to the same 10 MiB. This simulates object latency and per-stream
  bandwidth. There is no external cloud bucket, TLS, packet loss, shared
  WAN bandwidth ceiling or variable regional delay.
* [Workload](../../soak.mjs) starts with 10 seconds idle and 12 serial
  probes. Sixteen client loops staggered by 60 ms run for five minutes.
  Each of two tenants has four unpaced clients and four at about 2 MiB/s.
  Each loop cycles raw, gzip and tar.gz. On 429 the loop backs off two
  seconds. Slow clients and admission limits can reduce actual concurrent
  API work. After all outstanding reads finish there are 90 seconds idle,
  then six recovery reads.
* One-second samples include API resident memory from /proc/self/statm,
  Go heap allocation, heap in use and goroutines. UI reports Node process
  RSS, heap used, external memory and client connections. Memory is per
  process and excludes storage, relay and load generator. RSS may include
  retained allocator pages. No GC is forced. This measures a short sustained
  interval and recovery, not a proof of long-term leak freedom.

## Reproduction

Run `python3 verify.py` here to check the saved data or supply an extracted
workflow artifact directory. The script validates counts, per-tenant
digests, API reader closes, relay timing, resource samples, restart counts,
database snapshots and recovery. The JSON output includes times in ms
(first-byte median, completion median and completion p95), then memory
in MiB or process counts (initial median, five minute medians, load max
and median during seconds 60–89 of recovery). Input labels 1, 10 and 100
stand for raw, gzip and tar.gz respectively.

## Findings

All 28,153 sustained responses and 144 probe and recovery responses matched
their tenant-specific SHA-256 and 10 MiB decoded length. No 429s, other
failed reads, object close failures, container restarts, unexpected UI
storage calls or database checksum changes. Every job had a median of 16
in-flight client requests in every load minute. Admission and buffering
mean fewer simultaneous open objects. The optimized API averaged 0.36–4.24
open readers across the four runs, measured from object open to close.

### Memory

Sampled RSS in MiB. Each sequence shows the first and fifth load minute
medians, peak sample during load and idle median after draining.

| Mode | API | Storage | API RSS | UI RSS |
| --- | --- | --- | --- | --- |
| Standalone | Baseline | Local | 101 / 102 / 104 / 100 | 241 / 245 / 246 / 200 |
| Standalone | Baseline | Delayed | 103 / 104 / 105 / 101 | 238 / 241 / 241 / 196 |
| Standalone | Structured | Local | 104 / 106 / 112 / 105 | 269 / 274 / 288 / 260 |
| Standalone | Structured | Delayed | 102 / 104 / 108 / 100 | 243 / 251 / 264 / 224 |
| Multi-user | Baseline | Local | 104 / 106 / 106 / 104 | 234 / 235 / 237 / 192 |
| Multi-user | Baseline | Delayed | 105 / 105 / 106 / 101 | 236 / 241 / 242 / 196 |
| Multi-user | Structured | Local | 99 / 101 / 102 / 101 | 250 / 240 / 255 / 221 |
| Multi-user | Structured | Delayed | 100 / 100 / 105 / 102 | 243 / 239 / 263 / 224 |

API RSS leveled off within a few MiB after the first minute. The largest
UI footprint coincided with the highest throughput. In that standalone
structured run the UI started at 162 MiB and retained 260 MiB after idle.
Node external memory fell from a sampled peak of 159 MiB to 13 MiB and
used JS heap returned to 38 MiB. This is consistent with retained process
pages, but RSS alone cannot identify why. Go goroutines remained above
cold startup after idle. All object readers closed. A multi-cycle soak
with allocator and connection telemetry would distinguish reuse from
cumulative retention.

### Latency

Milliseconds for unpaced clients under sustained load. Count includes
paced clients. First byte and completion are measured from the client.

| Mode | API | Storage | Count | First byte p50 | Completion p50 | Completion p95 |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| Standalone | Baseline | Local | 1,678 | 272 | 1,927 | 2,444 |
| Standalone | Baseline | Delayed | 935 | 550 | 4,755 | 5,326 |
| Standalone | Structured | Local | 11,233 | 112 | 217 | 332 |
| Standalone | Structured | Delayed | 6,470 | 185 | 376 | 572 |
| Multi-user | Baseline | Local | 865 | 740 | 5,277 | 5,881 |
| Multi-user | Baseline | Delayed | 925 | 797 | 4,632 | 5,266 |
| Multi-user | Structured | Local | 3,021 | 875 | 903 | 1,012 |
| Multi-user | Structured | Delayed | 3,026 | 776 | 897 | 1,202 |

The relay and API independently confirmed the delay. Serial probe object
open medians were 1.5–2 ms local and 123–123.5 ms delayed across all jobs.
For the structured API, delayed serial raw reads took 458–460 ms versus
42–50 ms local. Compressed reads took 163–185 ms versus 35–39 ms local.
These probe groups are small (four raw and eight compressed per runner).

The optimized multi-user runs completed about 10 requests/s, matching
the configured Kubernetes client rate of 10 QPS. Under load, median
storage open was 1 ms local and 123 ms delayed, while first bytes took
875 and 776 ms. Storage latency alone cannot explain these waits. Vary
the authorization client rate independently and time admission, lookups
and SubjectAccessReview before assigning causality. Small inversions
across hosts are not evidence that a slower store makes reads faster.

[Machine-readable summaries](summary.jsonl) and [compressed measurements](raw)
include all eight jobs. The fixture uses synthetic data throughout.
