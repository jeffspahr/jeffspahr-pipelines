# Structured archive profiles, 2026-12-17

[Fork workload at 23f9e9abb](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50088940152).
The new variant (`structured`) keeps the [previous experiment](../2026-12-17-stress/README.md)
(`both`, plain-text detection plus a 32 KiB buffer). It recognizes common
timestamp prefixes and stdout/stderr F or P records before trying JSON or
regular expressions. It falls back for ambiguous messages, including those
with nested stream markers where the original parser selects the last match.
A successful JSON decode with no log field now skips a second validation.
Docker wrapper decoding and output formats are unchanged.

## Isolated archive CPU profiles

Go 1.27.5 on Apple M2, GOMAXPROCS=2. Median of five measurements per cell
using the same binary, text output to io.Discard, 2,048 repeated lines per
operation, about 512 payload bytes each. Includes scanning and buffering.
No storage, compression, HTTP or UI. Times are ms per batch.

| Record | Previous | Structured | Allocations before | Allocations after |
| --- | ---: | ---: | ---: | ---: |
| CRI stderr F | 31.346 | 0.213 | 45,063 | 4,102 |
| Kubernetes timestamp | 41.421 | 0.213 | 45,064 | 4,102 |
| Application JSON | 2.070 | 1.480 | 4,102 | 4,102 |
| Docker JSON | 3.147 | 3.149 | 10,248 | 10,248 |
| Plain text | 0.176 | 0.178 | 4,102 | 4,102 |

Regexp.tryBacktrack accounted for 68% and 61% of cumulative CPU samples on
the previous CRI and Kubernetes paths respectively. See [CPU top tables
and raw measurements](profiles). Docker JSON now takes the longest in
this fixture. Plain and Docker timings changed by less than 2%.

## Verification

Run at the evidence branch root, with a fresh output directory for profiles.

```sh
d=test/frontend-integration-test/log-load/results/2026-12-17-structured
bash "$d/profile.sh" /tmp/kfp-record-profiles
export KFP_ARCHIVE_EXPERIMENT=structured
go test -mod=readonly ./backend/src/apiserver/archive -count=1
go test -mod=readonly ./backend/src/apiserver/archive -run '^$' -fuzz '^FuzzTimestampRecord$' -fuzztime=45s -parallel=3
go test -mod=readonly ./backend/src/apiserver/{resource,server} -run '^Test(ConcurrentStalledArchiveCancellation|ArchiveBlockedClients)$' -v -count=3
(cd "$d" && python3 verify.py)
```

The archive tests cover output parity including timestamped text, JSON lines,
nested markers, invalid timestamps, UTF-8, compression and truncated inputs.
[Prefix fuzzing](fuzz.txt) ran 214,099 executions with no mismatch.
[Blocked reader and writer tests](blocked.txt) passed three repetitions.

## Concurrent results

Two standalone and two multi-user K3s runners each compared direct UI,
baseline API, previous and structured readers in forward and reverse order.
Each archive yields 10 MiB of normalized API output, with equal line counts
of all five record types. Direct UI preserves wrappers (10,907,648 bytes).
The size labels 1, 10 and 100 in the records identify raw, gzip and tar.gz
fixtures respectively. Each uses four concurrent clients, followed by a
six-client tar.gz wave with two normal reads, two clients paced near 4 MiB/s
and two intentional aborts. Two gzip recovery requests follow each wave.

Median completion in ms, 16 observations per cell including cold starts.

| Deployment | Encoding | Direct UI | Baseline API | Previous | Structured |
| --- | --- | ---: | ---: | ---: | ---: |
| Standalone | Raw | 218.6 | 1303.4 | 780.3 | 152.7 |
| Standalone | gzip | 263.6 | 1256.4 | 772.7 | 133.4 |
| Standalone | tar.gz | 245.5 | 1264.4 | 761.4 | 128.9 |
| Multi-user | Raw | 248.2 | 1154.5 | 676.9 | 178.6 |
| Multi-user | gzip | 244.9 | 1104.7 | 679.6 | 126.5 |
| Multi-user | tar.gz | 220.7 | 1105.4 | 694.8 | 118.0 |

The structured path reduced median completion time by 74–83% relative to
the previous optimization and 85–90% relative to baseline. During mixed
waves its normal reads took 106 ms standalone and 131 ms multi-user at the
median. Paced clients took 2.59 and 2.61 seconds respectively.

All 576 complete reads and 64 aborted prefixes matched the expected bytes
for the reader and tenant. All 480 API object readers closed without close
errors. Of the 16 client aborts per API variant, baseline and previous
each recorded 16 canceled copies. Structured recorded six, with both
canceled readers closing within 1 ms of the last abort in those three waves.
In four other waves all six copies finished before the first abort. In one
wave five finished before the first abort, and the sixth finished normally
27 ms after the last abort. Events are grouped by wave without individual
request IDs, so we cannot identify that final client. The direct UI has
no API reader timing. Fast upstream completion does not prove bounded
downstream buffering.

This synthetic mix compresses to about 115 KiB. These measurements do
not establish production latency, memory bounds, sustained throughput
or expected gains for Docker-heavy workloads. Keep the differential tests
and separate the timestamp shortcut from the JSON change in review.
