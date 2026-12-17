# Multi-user run log renewal

**The candidate passed the 15-second termination check.** The baseline
returned 403 for fresh reads but left both existing follows open for the
entire 17-second observation after denial. The candidate interrupted both
HTTP responses. Node fetch reported a stream error rather than clean EOF.

| Observation | Baseline | Candidate |
| --- | ---: | ---: |
| Idle follow ended after removal started | Still open | 3.433 s |
| Growing follow ended after removal started | Still open | 3.462 s |
| Last growing chunk after a fresh 403 | 16.195 s | 3.209 s |
| Chunks received by unaffected B after denial | 17 | 17 |
| Refilled A follows after restoring permission | Not reached | 4 of 4 |
| Fifth A follow | Not reached | 429, Retry-After 2 |

The test sampled one revocation offset. Periodic renewal allows data to
arrive until the next authorization check. These timings do not establish
an instantaneous cutoff or an upper bound for every revocation offset.

| Test revision | Run | Observations |
| --- | --- | --- |
| [main e141d3697 with fixture](https://github.com/jeffspahr/jeffspahr-pipelines/commit/ae7daa95c4bf425b712787a121f7796441cdb083) | [Baseline](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50158772438) | [JSON lines](baseline.jsonl) |
| [e46d65ae3 with fixture](https://github.com/jeffspahr/jeffspahr-pipelines/commit/3609bd23e32505a11fc4a52d3faaa73c18d79579) | [Candidate](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50159422484) | [JSON lines](candidate.jsonl) |

## Procedure

The [workflow](../../../../../.github/workflows/log-qualification-local.yml) builds
the Go API and runs a disposable [K3s fixture](../../run.sh) with MariaDB, two
namespaces and real Kubernetes Pod logs and SubjectAccessReviews. The candidate
grants the API service account get on namespaces to check the namespace UID.
The [driver](../../revoke.mjs) sends synthetic test identities directly to the
multi-user run/node HTTP API. It opens one idle and one growing follow for
caller A, and a growing follow for caller B. The growing Pods emit one line per
second.

1. Allow all three streams to continue for 16.5 seconds, longer than one lease.
2. Delete A's test RoleBinding, confirm a new finite read returns 403 and watch
   for 17 more seconds. Require both existing A streams to abort within 15
   seconds from the start of removal. Normal EOF fails this check. Require B
   to continue receiving chunks without reconnecting.
3. Restore A's binding, verify a finite read and reopen all four allowed follows.
   A fifth must return 429 with a two-second retry delay.

Times use the driver's monotonic clock. A null end means no termination during
observation. Negative last-chunk offsets mean the last received data preceded
the fresh denial. Read counts represent client chunks, not individual lines.
This focused check does not qualify ingress identity, archive transfers or
sustained capacity.

To repeat, check out the linked test revision in a disposable fork. Set the
workflow's repository guard and push trigger to the test fork and branch, then
push that branch. The baseline assertion failure is intentional. Both runs save
the observations before teardown.
