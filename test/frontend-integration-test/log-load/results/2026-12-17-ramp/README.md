# Independent API log load steps and recovery

[Four fork runners](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50153012287)
tested candidate `ce7683c6b`, the merge of main `e141d3697` with
kubeflow/pipelines#16562 at `5ae267cf8`. Fork commit `3104e2ff0` adds
measurement tooling only. Each deployment has two runners, one increasing
and one decreasing the viewer count and reversing the order of the profiles.
The [workflow](../../../../../.github/workflows/log-qualification-local.yml)
builds the KFP API binary and Node server. Reproduce the analysis here
with `python3 summarize.py` or pass the unzipped artifact directory.

## Method

The target is **50 staggered viewers**, each making one finite read per
ten seconds. Compare 10, 50, 100 and 250 viewers, staggered uniformly
or synchronized into one wave per ten seconds. The API reader uses local
SeaweedFS, real K3s Pods, MariaDB and an unchanged synthetic data set.
The single API replica has a 2 CPU / 1 GiB limit, 10 QPS / 20 burst
per log Kubernetes client, and default admission budgets. Two host CPUs
are shared between K3s and MariaDB. Other CPUs separate the control driver
from the UI and log driver. Each profile and load level starts a fresh
API Pod and Node process, with test UI Kubernetes and storage clients
pointed at a denying responder. Actual browser rendering and network
policy enforcement require separate tests.

[The driver](../../measure.mjs) sends 80% of log requests for tenant A
and 20% for tenant B. Expected responses cycle through live and imported
archive sources of roughly 4 and 256 KiB. Every successful response
must match the complete expected bytes. The trial starts with preflight
and three idle seconds, then 15 seconds without logs, 20 seconds with
two polling cycles and 15 seconds of recovery with 16 staggered probes.
Background traffic is four run lists and four task lists per second
throughout. Recovery starts after outstanding reads drain. The driver
does not retry failed loads. It records HTTP responses, Retry-After,
client dispatch delay and eight-second timeouts.

The per-runner table in [summary.csv](summary.csv) uses nearest-rank p95
for successful requests. Compare each control operation against its own
no-log p95, requiring less than 10% growth and zero control errors.
A workflow success means the experiment completed. It does not imply
the p95, overload or recovery criteria passed. The wait counter counts
client-side throttling messages only. Log levels can hide waits. The
UI RSS and connection samples are end-of-window observations. The short
intervals are sensitive to outliers and cannot establish sustained
capacity, resource ceilings, mixed-version readiness or rollout safety.

## Results

**Fail the switch gate.** All 400 logs at the declared 50-viewer staggered
level matched their expected bytes. Task-list p95 exceeded the 10% budget
on three of four runners. Small no-log windows contain only 60 observations
per operation. Repeat on representative deployments before attributing
the regressions or selecting a lower target.

| Mode | Order | Task p95 baseline to load (ms) | Change | Run-list p95 change |
| --- | --- | --- | ---: | ---: |
| Standalone | Increasing | 3.541 to 3.560 | +0.56% | −12.09% |
| Standalone | Decreasing | 3.375 to 4.515 | +33.76% | +6.62% |
| Multi-user | Increasing | 7.517 to 10.232 | +36.12% | −7.46% |
| Multi-user | Decreasing | 4.600 to 6.003 | +30.49% | −2.45% |

Validated reads across two runners per mode and two ten-second cycles per
profile. The denominator applies separately to each column.

| Viewers | Offered | Standalone staggered | Multi-user staggered | Standalone synchronized | Multi-user synchronized |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 10 | 40 | 40 | 40 | 39 | 40 |
| 50 | 200 | 200 | 200 | 76 | 55 |
| 100 | 400 | 400 | 400 | 120 | 81 |
| 250 | 1,000 | 535 | 468 | 175 | 132 |

3,001 of 6,560 load requests succeeded. All 3,559 other requests returned
HTTP 429 with a two-second retry delay. All 512 recovery probes and 12,800
background requests succeeded. In five of 32 trials at least one background
p95 was still 10% or more above baseline during recovery. MariaDB peaked
at nine connections on each runner and reported zero connection-limit
refusals. Database snapshots matched, no API restarted and no UI client
contacted the denying responder. The [raw traces](raw) are gzip-compressed.
