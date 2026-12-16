# Direct and API-backed log reads

[Experiment](https://github.com/jeffspahr/jeffspahr-pipelines/commit/0bfbd25a5) · [Eight passing jobs](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/49742788127)

## Decision

Keep the API reader available for review. Investigate large archive completion before declaring performance parity or changing the default. The extra time occurs after the first byte. Measure the archive stream at the storage client, API response and UI relay, including chunk sizes and backpressure. There is no evidence here to justify a database queue, CPU reservation or a higher global admission limit.

## What users saw

Mean of four runner p95s in ms per deployment, fixed data during polling. Each cell gives direct → API.

| Measurement | Standalone | Multi-user |
|---|---:|---:|
| First byte, mixed | 27.33 → 12.26 | 43.99 → 14.65 |
| Complete, mixed | 27.78 → 26.79 | 44.46 → 35.80 |
| Complete, live 4 KiB | 16.69 → 12.39 | 27.82 → 15.09 |
| Complete, live 256 KiB | 29.20 → 26.30 | 51.11 → 37.26 |
| Complete, archived 4 KiB | 19.74 → 7.11 | 18.01 → 10.82 |
| First byte, archived 256 KiB | 10.54 → 7.36 | 13.61 → 9.88 |
| Complete, archived 256 KiB | 11.16 → 29.30 | 14.48 → 36.60 |

The large archive regression appeared on every runner both with and without writes. Size and pod name vary together. The endpoint measurements cannot identify the responsible component.

## Other API operations

Loaded p95 in ms, direct → API. The last column counts API runs with at least 10% higher p95 than their own no-log baseline, out of four per mode. That is a review signal, not a capacity guarantee.

| Phase and operation | Standalone | Multi-user | Standalone / multi-user flags |
|---|---:|---:|---:|
| Fixed run lists | 8.95 → 9.29 | 12.31 → 12.32 | 0 / 2 |
| Fixed task lists | 3.80 → 3.99 | 10.33 → 10.26 | 0 / 2 |
| With writes, run lists | 6.10 → 7.07 | 9.61 → 9.67 | 2 / 1 |
| With writes, task lists | 4.16 → 3.99 | 9.88 → 10.15 | 0 / 2 |
| Submissions | 41.48 → 16.87 | 34.82 → 23.82 | 1 / 2 |

During writes standalone run-list p95 was higher on all four hosts with the API reader. The average increase was 0.97 ms. Multi-user submission p95 rose more against its own baseline with the API than with direct on all four hosts. One host rose 60% from 19.6 to 31.3 ms. The direct submission means include unusually slow baselines on one host per mode. Do not infer a submission speedup. Repeat these two signals with longer matched write windows before attributing them to an implementation fault. Each submission p95 uses just 60 samples.

## Delivery, authorization and cancellation

All 12,480 measured finite reads matched the exact tenant, source and payload. All 19,968 run lists, 19,968 task lists and 1,920 submissions passed. Each multi-user reader denied the other tenant in both directions for live and archive reads, 32 HTTP 403s in total. The API-backed UI made no calls to its blocked infrastructure endpoints. All 64 finite client aborts after a partial read were followed by successful retries. This checks client cancellation and recovery, without timing upstream resource release.

Only the API exposes follow. The first record p95 was 201 ms standalone and 19 ms multi-user across 128 and 32 sequential opens respectively. Both rounds on every host reached the expected limit of 16 standalone or four per multi-user caller. Additional opens returned 429 with two-second retry guidance. Finite reads remained available and another multi-user tenant could follow. One second after abort the driver began successfully refilling every slot. These short checks do not qualify sustained slow followers.

## Method

Both readers ran through the same UI route on each of eight VMs with fresh K3s fixtures, shared server CPUs and counterbalanced reader order. The workflow built the fork's combined PR snapshot at dd2de6cff with client configuration from 6264e145c, excluding experimental queue and timing changes. The fork snapshot was held fixed. This does not certify later PR heads.

Each fixed trial used the same checksummed 516 runs and 1,548 tasks. After warmup, two idle and two loaded 48-second windows alternated in balanced order. The separate write phase used one idle and one loaded 60-second window. Each second included four lists each of runs and tasks. Writes added one accepted run per second without a workflow controller. During polling, five jittered reads per second modeled 50 viewers refreshing every ten seconds. This does not establish a safe synchronized burst size. Document that tested workload and stagger refreshes.

The [workflow](https://github.com/jeffspahr/jeffspahr-pipelines/blob/0bfbd25a518a082dd9db72fea0bd2ed66f45aa68/.github/workflows/log-qualification-local.yml) pins the build inputs. While artifacts are available, download them with `gh run download 49742788127 -R jeffspahr/jeffspahr-pipelines -D raw` and run `python3 analyze.py` to verify the raw data and regenerate [hosts.csv](hosts.csv). The [gate records](gates.json) and [summary](summary.txt) are retained here. Host digits encode reader order (1 is API first) and phase order (1 is loaded first).

The summary gives direct and API values, relative change, count of higher API values and, for change rows, count at or above the review threshold.
