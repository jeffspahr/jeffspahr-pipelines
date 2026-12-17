# Multi-user authorization and repeated UI memory measurements

[Fork run](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50098415831)
at `8edd1b432`. Two fresh K3s runners for each log SubjectAccessReview
client setting (10, 25, 50 and 100 QPS), plus two standalone controls.
The only API tuning variable is `KFP_LOG_SAR_CLIENT_QPS`. All bursts
stay at 20, the Pod client at 10 QPS and the structured archive reader
and UI streaming path stay enabled. Storage uses the local relay with
no delay or bandwidth cap. Hosts may have different CPU speeds.

## Design

Each runner starts one API and one Node UI for the entire job. The same
two header-authenticated tenants request imported logs. Each has four
unpaced readers and four paced near 2 MiB/s. Responses contain 10 MiB of
normalized structured logs from raw, gzip and tar.gz objects. This workload
does not measure live Pod reads, bearer token authentication or unrelated
API operations. The exercise uses real Kubernetes SubjectAccessReviews.

Each runner executes 12 serial probes, four cycles of 60 seconds of load
plus drain and 60 seconds idle, then a diagnostic and six recovery reads.
Client loops back off two seconds on HTTP 429. The steady interval spans
seconds 10–60 of load, excluding the initial token burst. Client throughput
counts all successful completions during that interval. Unpaced latency
includes successful requests started during the interval. Authorization
summaries include all requests entering authorization in the interval.

The [timing wrappers](../../../../../backend/src/apiserver/client/cycle.go)
observe client-go's token bucket Wait and HTTP RoundTrip through response
headers. The review duration includes both plus serialization and decoding.
Identity includes caller admission. Scope includes the SQL scope lookup.
These are distinct stage distributions, so their medians cannot be added
to reconstruct end-to-end percentiles. The timer check uses a separately
drained 5 QPS bucket and a local API stub delayed by 5 ms.

UI resident memory, heap, external allocations, array buffers, sockets,
active resources and glibc mallinfo2 are sampled every second. Idle
summaries use the last 15 seconds of each rest. Only after the fourth
rest does the harness run two explicit JS collections and then a single
[glibc malloc_trim](../../allocator.c). Each diagnostic step is separated
by 1.5 seconds. The trim probes how many free pages can be returned.
It is not a production change. Native allocator statistics exclude some
mappings, and free space in an arena does not imply resident physical RAM.

## Reproduce checks

From the repository root on the evidence branch, run the following.

```sh
go test -mod=readonly ./backend/src/apiserver/client -run '^TestReviewTiming$' -count=3 -v
cd test/frontend-integration-test/log-load/results/2026-12-17-cycles
python3 verify.py
```

The verifier accepts an optional directory of extracted workflow artifacts.
The summary uses milliseconds for [median, p95] latency pairs, MiB for
memory and counts for connections, handles, active clients and requests.

## Authorization results

Values below are medians of four cycle statistics on each runner. Ranges
span the two runners. HTTP 429 counts sum both jobs. Latencies are in ms.

| SAR client QPS | Reads/s | Token wait p50 | SAR HTTP p50 | Scope SQL p50 | First byte p50 | Completion p50 | Completion p95 | 429 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 10 | 10.0 | 860–863 | 1.3–1.4 | 0.7–0.8 | 868–871 | 899–902 | 1,108–1,116 | 0 |
| 25 | 25.0 | 281–288 | 1.3–1.4 | 0.7–0.8 | 295–299 | 323–326 | 425–434 | 3 |
| 50 | 45.1–46.3 | <0.01 | 3.3–5.2 | 4.3–6.1 | 94–98 | 174–177 | 268–277 | 14 |
| 100 | 25.7–31.8 | <0.01 | 6.3–11.1 | 8.8–14.3 | 135–158 | 256–325 | 408–482 | 12 |
| Standalone | 46.9–49.5 | n/a | n/a | n/a | 84–90 | 162–170 | 246–266 | 0 |

The dedicated log SAR token bucket explains nearly all the wait at 10 QPS.
At 25 QPS it still dominates. At 50 QPS the median token wait is about one
microsecond and completion approaches standalone. At 100 QPS both hosts
ran slower than the 50 QPS hosts even though neither setting had material
token waits. Both scope lookup and HTTP transport took longer. CPU capacity
and runner variation were not controlled across jobs. This does not show
that increasing the limit from 50 to 100 caused the slowdown.

75,896 complete responses matched their byte counts and tenant digests,
including 52,995 multi-user responses. All corresponding object readers
closed cleanly. All 53,013 multi-user reviews recorded one limiter wait at
the configured rate. There were 29 HTTP 429 responses out of 75,925 total
requests. Per-cycle counts imply 11 rejections before review and 18 after
review. The server can reject before or after the SAR, including when it
cannot obtain a lookup slot. These traces cannot distinguish individual
rejection sites. No 429 occurred in standalone. There were no other
request errors, container restarts or database snapshot changes.

For this workload, 50 is a useful tuning candidate for the log-specific
client. Measure the target cluster's review budget across replicas and
background API latency first. Keep the Pod client independent. A same-host
comparison with rejection-site counters would clarify capacity limits
before considering any default change.

## UI memory

The table shows Node RSS in MiB for each runner. The first four columns
are consecutive idle medians. The last two are snapshots after forced
JavaScript GC and after the native allocator trim.

| Mode / QPS / replica | Idle 1 | Idle 2 | Idle 3 | Idle 4 | After GC | After trim |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Multi 10 A | 218 | 217 | 218 | 208 | 208 | 122 |
| Multi 10 B | 228 | 228 | 228 | 228 | 228 | 126 |
| Multi 25 A | 239 | 245 | 238 | 237 | 237 | 126 |
| Multi 25 B | 239 | 241 | 244 | 244 | 244 | 126 |
| Multi 50 A | 240 | 269 | 248 | 238 | 238 | 126 |
| Multi 50 B | 241 | 264 | 264 | 258 | 258 | 127 |
| Multi 100 A | 237 | 240 | 246 | 246 | 246 | 121 |
| Multi 100 B | 248 | 250 | 251 | 253 | 253 | 126 |
| Standalone A | 237 | 255 | 249 | 252 | 252 | 125 |
| Standalone B | 253 | 257 | 260 | 256 | 256 | 127 |

The same Node PID served all four cycles per job. Across all 40 idle
windows the median used JS heap was 38.36–38.66 MiB, external memory
13.22 MiB and array buffers 0.35 MiB. Every idle median had zero client
connections, three active resources and zero active reads. glibc reported
9.43–10.72 MiB allocated in arenas and 91–149 MiB free. Explicit GC
changed RSS by less than 0.2 MiB on each host. Trimming released 86–131
MiB. These results point to allocator retention. They do not exclude a
slower leak or establish a need for a runtime trim hook.

See [per-cycle data](summary.jsonl), [compressed observations](raw) and
the [timer validation](timer.txt). The verifier tolerates one millisecond
of timer rounding on the 60-second idle window.
