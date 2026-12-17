# Concurrent archive validation, 2026-12-17

[Fork workflow](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50086664642)
at `b07bba3c5`. Two standalone and two multi-user K3s hosts. Each runs the
direct UI, baseline API, and API with the plain-text shortcut and 32 KiB
buffer through separate UI processes, reversing the order on the second pass.
The two tenants have distinct content at the same workflow and Pod names.

## Workload

The fixture in `../../structured.py` mixes Docker JSON wrappers, CRI stderr,
timestamp-prefixed Kubernetes records, application JSON containing a CRI-like
string and plain UTF-8. Each object contains 20,480 lines. Pod suffixes in
the raw data identify encodings, **not sizes**. 1 means raw, 10 means gzip,
and 100 means single-entry tar.gz. Each produces 10 MiB through the API.
Direct UI reads preserve wrappers (10,907,648 bytes). Each reader has a
separate expected SHA-256 per tenant, computed during fixture creation.
The API variants must agree exactly. These synthetic records compress to
about 115 KiB, so this is primarily a decoding and delivery test.

Each pass uses four concurrent reads per encoding, then six simultaneous
tar.gz reads (two normal, two paced at about 4 MiB/s, two aborted after
at least 64 KiB and a 150 ms pause), then two gzip reads after a 250 ms
gap. The workload uses `../../stress.mjs`. Run `python3 verify.py` here
to check the client evidence and API object reader records. Each
`fixtureReader` line records open and close times in Unix milliseconds,
context cancellation, copy error and close error, in that order. The
direct UI does not use the API object reader. Timing includes client
hashing and any pacing. Small samples include cold starts.

## Independent local checks

Run from the repository root with Go 1.27.5.

```sh
go test -mod=readonly ./backend/src/apiserver/archive -count=1 -run 'TestStructuredArchiveParity|TestArchive' -v
for v in main both; do
  KFP_ARCHIVE_EXPERIMENT=$v go test -mod=readonly ./backend/src/apiserver/resource -run '^TestConcurrentStalledArchiveCancellation$' -count=3 -v
  KFP_ARCHIVE_EXPERIMENT=$v go test -mod=readonly ./backend/src/apiserver/server -run '^TestArchiveBlockedClients$' -count=3 -v
done
```

All passed. Text with and without timestamps and JSON lines matched baseline
across encodings. Truncating the gzip footer or cutting the tar.gz mid-entry
returned errors. Twelve context-aware synthetic readers per trial stalled
mid-read, then closed on cancellation. Six loopback HTTP clients per trial
stopped consuming 100 MiB gzip-expanded streams. Cancellation started only
after all six writes had blocked for at least 100 ms. All copies returned
errors within 1 ms of cancellation. These tests isolate the Go resource
manager and HTTP response writer respectively. They exclude the UI and
real object storage.

## Results

All four jobs passed. All 432 completed responses matched their expected
length and digest, including all 48 paced and 48 recovery reads. All 48
deliberately canceled reads had the expected tenant-specific prefix.
The first run counted Node iterator cleanup throwing AbortError after our
explicit abort as a failure. The rerun accepts this only after a deliberate
client abort. All numbers here use the corrected run alone.

Median completion in milliseconds, 16 observations per cell at concurrency
four. Compare readers within each deployment. Runner CPU speed varied
between jobs and the relative ordering of standalone and multi-user flipped
between the pilot and rerun.

| Mode | Input | Direct UI | Baseline API | Optimized API |
| --- | --- | ---: | ---: | ---: |
| Standalone | Raw | 241 | 1,289 | 787 |
| Standalone | gzip | 253 | 1,271 | 745 |
| Standalone | tar.gz | 281 | 1,272 | 761 |
| Multi-user | Raw | 170 | 836 | 496 |
| Multi-user | gzip | 162 | 797 | 474 |
| Multi-user | tar.gz | 173 | 785 | 484 |

The optimized API took 38–41% less time than baseline. It still took
roughly three times as long as direct UI reads, which skip normalization.
In the six-client waves, normal optimized reads had medians of 842 ms
standalone and 545 ms multi-user, versus 1,360 and 781 ms for baseline.
Optimized paced reads finished in 2.58 and 2.62 seconds at the median.

All 320 API object readers closed without close errors. Only the 32 planned
API cancellations recorded canceled contexts and failed copies. From the
last client abort in each pair until both canceled readers closed, the
observed range was 1–108 ms optimized and 5–63 ms baseline (eight waves
each). This is a wave measurement, not a per-request bound. No server-side
close measurement was made for the 16 direct UI cancellations.

The sample supports the optimization for this mix. It does not establish
production capacity, sustained memory use or distant storage behavior.
Profile structured record normalization separately before extrapolating
the plain-text improvement to mixed workloads.
