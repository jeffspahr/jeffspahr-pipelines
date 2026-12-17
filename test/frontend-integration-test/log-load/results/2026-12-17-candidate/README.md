# Run Details log qualification, December 17, 2026

**Do not switch the default.** Both modes missed the background p95 budget.
An idle multi-user follow also remained open after access was withdrawn.
Keep API streaming opt-in and the direct reader available for rollback.

This compares the direct Node reader with API streaming for the existing run/node
route. The [candidate](https://github.com/jeffspahr/jeffspahr-pipelines/commit/ce7683c6bbcb8e4dabebb745de573a4b0d9c6fe3)
combines [main](https://github.com/kubeflow/pipelines/commit/e141d3697dd66d631f04b24ce40e89ad54151532)
and [the archive optimization](https://github.com/kubeflow/pipelines/pull/16562/commits/5ae267cf8c676071ebb3a212fac4b488c5fc98dc).
All changes on top are test fixtures and reporting. Delegated delivery was disabled.

## Decision by gate

| Gate | Result |
| --- | --- |
| Accurate 1, 10 and 100 MiB transfers | Pass in both modes |
| Rendered logs, tenant denial, two replicas and rollback | Pass within the fixture scope below |
| Follow saturation, cancellation and refill | Pass in both modes |
| Revocation of an open stream | Fail in all four multi-user trials |
| Background latency at 50 staggered viewers | Fail in both modes |
| Overload and recovery | Correct retry signals and successful probes, incomplete latency recovery |

The [isolated ramp](https://github.com/jeffspahr/jeffspahr-pipelines/blob/e96ee4d7fe7f36f04f4a8f6a001f6c6a9b9660d5/test/frontend-integration-test/log-load/results/2026-12-17-ramp/README.md)
used 10, 50, 100 and 250 viewers. At 50 staggered viewers, 400/400 responses
matched but three of four hosts exceeded the task-list budget. The increases
on those hosts were 33.76% standalone and 36.12% and 30.49% multi-user.
At 50 synchronized opens, only 76/200 standalone and 55/200 multi-user requests
succeeded. These are raw HTTP waves without browser retries. Across all levels,
every rejection returned 429 with a two-second retry delay. All 512 recovery
probes succeeded, but five of 32 trials still exceeded the latency budget
on at least one background operation during recovery. Each baseline had only
60 samples per operation. See the longer paired trials below.

## Matched load

The target was 50 viewers per replica polling every ten seconds. Require correct
bytes, no timeouts or rejected requests at target and **less than 10%** increase
in p95 for each unrelated operation against that reader's own no-log window.
Evaluate each host and phase before aggregating. A successful workflow only
means data collection completed. A failed comparison blocks the switch even when
the direct reader also misses the budget.

Both readers delivered all 17,280 measured responses combined. All 59,136
background operations succeeded. The API missed 19 of 40 p95 comparisons
and the direct reader missed 13 of 40. Neither reader established a passing
baseline under this budget. A regression relative to no logs does not identify
the cause. Repeat with longer steady windows on representative hardware and
separate CPU scheduling, client waits, database demand and authorization cost
before tuning admission.

| Mode | Reader | Run list misses | Task list misses | Submission misses |
| --- | --- | ---: | ---: | ---: |
| Standalone | Direct | 2/8 | 4/8 | 1/4 |
| Standalone | API | 4/8 | 3/8 | 0/4 |
| Multi-user | Direct | 1/8 | 4/8 | 1/4 |
| Multi-user | API | 3/8 | 6/8 | 3/4 |

For API reads during submissions, the mean of host percentage changes was
+11.22% for standalone run listing and +11.21% for multi-user run listing.
Multi-user task listing averaged +15.90% and submission +17.70%. With a fixed
dataset, mean p95 first byte improved from 29.81 to 12.03 ms standalone and
47.50 to 16.14 ms multi-user. Mean p95 completion of 256 KiB archives improved
from 12.25 to 7.88 ms and 16.91 to 12.69 ms respectively.

At most two staggered client requests overlapped. API-reader peak sampled RSS
was 191 MiB for Node and 34 MiB for the API rounded up. MariaDB peaked at
four of 151 connections with no connection-limit refusals. See the CSV and raw
samples for CPU, storage, UI connections and dispatch delay. The paired trials
did not scrape all upstream demand, wait histograms or stream metrics or test
a full 30-minute lifetime. Add those measurements to the release-image repeat.

Each of four hosts per mode ran both readers on fresh clusters. In
[paired.csv](paired.csv), the first host digit selects direct first (0) or API
first (1). The second reverses the order of quiet and loaded windows. Each
reader gets a ten-second warmup excluded from totals, two 48-second fixed-data
windows per condition, then one 120-second window per condition with submissions.
For each condition that yields 384 fixed-data and 480 write-phase samples per
list operation, plus 120 submissions. Submit creates a run and Workflow with no
execution controller. Counts and checksums bracket the fixed phase. The write
phase grows the database, so interpret host variability and ordering effects
before attributing a latency change to one component.

- One API replica under test (2 CPU, 1 GiB cap), one Node process, K3s v1.33.4,
  MariaDB 11.4 and SeaweedFS 4.54. The database and cluster share two CPUs.
  The background driver and UI/log client use separate CPUs. Direct Pod routes
  avoid port forwarding. The UI points at denial endpoints for direct dependencies
  in API trials. Network isolation is tested separately below.
- Four run lists and four task lists per second, plus one submission per second
  in write windows. One full log request per 200 ms slot with seeded jitter.
  An 80/20 caller split rotates through 4 and 256 KiB live and imported logs.
  The same calls and timing offsets are replayed for both readers.
- Pod and access-review budgets each use 10 requests/s, burst 20. API admission
  allows 32 active reads including 16 follows. Multi-user caller limits are 8/4
  and namespace limits are 16/8. No authorization tuning is applied.
- Timings are milliseconds. Each host uses nearest-rank p95. Summary times
  average host p95s, without pooling samples. In the CSV, `past` means imported,
  `init-driver` means 256 KiB, `first` means first response chunk and `ms`
  means full delivery. Inflight counts are client observations. RSS, CPU and
  connection statistics are sampled, so short peaks can be missed.

## Large responses

All 960 timed and 48 warmup responses matched. Mean host p95 completion
in milliseconds, direct → API.

| Source | Size | Standalone | Multi-user |
| --- | ---: | ---: | ---: |
| Live | 1 MiB | 54.0 → 46.3 | 91.4 → 66.9 |
| Live | 10 MiB | 373.4 → 331.1 | 522.3 → 533.8 |
| Live | 100 MiB | 3330.8 → 3218.6 | 4912.2 → 4753.2 |
| Archive | 1 MiB | 24.2 → 11.3 | 30.7 → 15.0 |
| Archive | 10 MiB | 64.4 → 43.3 | 86.2 → 52.3 |
| Archive | 100 MiB | 381.7 → 288.5 | 530.7 → 388.2 |

The [previous large-archive gap](https://github.com/jeffspahr/jeffspahr-pipelines/blob/58fa89553e1a92df995581ae2e3ab6954f5ac5f3/test/frontend-integration-test/log-load/results/2026-12-17/README.md)
did not recur. The concurrent matched tests below the MiB range use a different
workload. Compare readers within each experiment.

[transfers.csv](transfers.csv) covers two hosts per mode, alternating the first
reader and rotating source, size and tenant. Each host ran 20 timed rounds and
one excluded warmup per case. The driver compared every SHA-256 and byte count
with the generated fixture. These are sequential identity-encoded plain-text
transfers. They do not establish concurrency, remote storage performance or
structured-record compatibility.

## Denial, cancellation and rollout

The paired jobs confirmed 32 cross-tenant denials and 64 successful retries
after cancellation. API follow saturation and refill passed 16 rounds.
In a separate end-of-trial check on each multi-user API host, the fixture
removed the caller's read binding during an idle follow. Fresh reads returned
403, but all four existing streams stayed open throughout a further 20 seconds
until client cancellation. This exceeds the proposed 15-second lease. No new
output was produced, so this observation establishes missing termination only.
Recheck access and source binding independently of read activity and test
termination, buffered output and capacity release for idle and active streams.

[Rendered Run Details](https://github.com/jeffspahr/jeffspahr-pipelines/blob/0119c9d439d91065fd2d80e7dcf04eceef3751aa/test/frontend-integration-test/log-load/results/2026-12-17-browser/README.md)
passed in Chrome under `/pipeline/` in both modes. With synthetic graph metadata
and injected caller headers, the isolated Node process served real API reads
for the executor and driver, including imported logs and native archives after
Pod deletion. Multi-user access to the other tenant returned 403.

Separate controlled browser responses exercised five simultaneous pages,
non-overlapping refresh as logs grew from 4 to 8 KiB, reconnect, 429 with a
15-second retry delay, 503, task changes and navigation. Cancellation reached
the API shim. These checks do not prove production ingress identity, release
of the final upstream connection, arbitrary custom layouts or the System Logs
artifact path.

The loopback-only UI in Kind ran direct, isolated API, then direct again in
each mode. With one growing consumer, one unread growing stream and remaining
idle follows, the next open returned 429 with `Retry-After: 2` and no source-miss
marker. Finite requests continued and a second multi-user caller could follow.
After cancellation, refill and a successful finite check took 2.43 s standalone
and 1.11 s multi-user, including a deliberate one-second delay.

For each deployment mode, a two-replica Node Deployment switched from direct
to API, rolled back, then switched to API again. All 50 standalone and 49
multi-user sampled service reads during transitions matched. Across both
replicas and all five checkpoints per mode, 80 reads returned exact bytes
and ten cross-tenant probes returned 403. Checks included driver and executor,
imported archives and native fallback after Pod deletion. At every API-mode
checkpoint each UI replica could connect to the backend, could not connect
to Kubernetes or storage and had no mounted service account token. This
fixture exercised the log route with a test image and synthetic identity,
not a complete deployment upgrade.

The [initial rollout](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50153398217)
returned 404 after standalone Pod deletion. That fixture only seeded the dated
archive partition. The rerun configured a separate standalone native prefix
(`artifacts`) and seeded the matching objects. No product code changed.
The tests cover a configured layout. They do not establish parity for every
operator layout or a populated upgrade.

## Reproduce

Run `python3 verify.py` in this directory to read [compressed observations](raw/)
and regenerate both tables. The script checks fixture and sample integrity and
prints measured changes and revocation observations. Review those against the
criteria above independently of script exit status.

To collect data again on a disposable fork, check out the listed revision, adjust
the repository guard and push trigger in each workflow to your test fork and
branch, then push that branch. The workflows record the build commands, fixture
setup, resources and order. Use a fresh runner for each matrix entry.

| Suite | Workflow at tested revision | Run |
| --- | --- | --- |
| Paired readers and revocation | [c738b6cc1](https://github.com/jeffspahr/jeffspahr-pipelines/blob/c738b6cc1e66a93e5ed6c5e6e1f70f5b34225f92/.github/workflows/log-qualification-local.yml) | [8 hosts](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50152980473) |
| Large transfers and isolation | [855437c97](https://github.com/jeffspahr/jeffspahr-pipelines/blob/855437c9752d1264093b6e14cd9f9d78d088c677/.github/workflows/log-qualification-local.yml) | [5 hosts](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50153066320) |
| Rolling deployment | [75541d79f](https://github.com/jeffspahr/jeffspahr-pipelines/blob/75541d79f082120e1c7681e6bed2af9eaca57fac/.github/workflows/log-qualification-local.yml) | [2 hosts](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50154730684) |
