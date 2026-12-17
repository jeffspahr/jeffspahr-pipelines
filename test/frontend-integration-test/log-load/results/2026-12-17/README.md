# Large log delivery on merged main

[Eight passing jobs](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50070894796) · [Fixture](https://github.com/jeffspahr/jeffspahr-pipelines/tree/7c687cf38854ba4ffa39defda82e34905b729e2d/test/frontend-integration-test/log-load) · [Application revision](https://github.com/kubeflow/pipelines/commit/84f2daa50b9586e058d694e7582c5f28e6dbfcbf)

Keep API delivery opt-in pending archive work. On all eight runners, imported archive completion was slower through the API at every size. Live reads generally improved. All 1,920 measured responses and 96 warmups matched their byte counts and SHA-256 digests. No measured transfer exceeded the browser scheduler's 30-second deadline. The slowest was a 100 MiB API archive at 9.50 seconds.

## Mean of four runner p95s in milliseconds

Each pair shows direct UI → API-backed UI. Startup measures dispatch to first body chunk. Completion includes consuming and hashing the entire response.

| Mode | Source | MiB | Startup | Completion |
|---|---|---:|---:|---:|
| Standalone | Live | 1 | 55.8 → 15.9 | 57 → 43 |
| Standalone | Live | 10 | 345.3 → 15.1 | 381 → 362 |
| Standalone | Live | 100 | 3143.5 → 16.7 | 3310 → 3061 |
| Standalone | Archive | 1 | 22.7 → 9.6 | 27 → 88 |
| Standalone | Archive | 10 | 29.3 → 14.7 | 72 → 775 |
| Standalone | Archive | 100 | 30.3 → 14.4 | 404 → 7509 |
| Multi-user | Live | 1 | 54.6 → 14.7 | 56 → 39 |
| Multi-user | Live | 10 | 285.7 → 16.3 | 314 → 262 |
| Multi-user | Live | 100 | 2472.4 → 16.9 | 2613 → 2336 |
| Multi-user | Archive | 1 | 21.0 → 11.0 | 24 → 82 |
| Multi-user | Archive | 10 | 26.3 → 14.5 | 59 → 655 |
| Multi-user | Archive | 100 | 26.3 → 14.5 | 339 → 6391 |

## Scope

Each dedicated K3s runner alternated both built UI servers on the same fixture through /pipeline/k8s/pod/logs. The API-backed UI had its infrastructure clients pointed to a denial responder. Four runners per mode varied size order and reader order. Each condition had one warmup and 20 measured reads per runner, evenly divided across tenants. The client used identity encoding, streamed sequential requests with a 60-second safety deadline and paused 150 ms between reads. Kubelet rotation was raised to 256 MiB so the entire live log remained available.

These are numbered, padded 512-byte lines and plain imported objects. Other line lengths, compressed archives, concurrent polling, slow clients, browser rendering and memory under load need separate evaluation. A fast first byte does not measure when Run Details displays the complete text.

The [archive reader](https://github.com/kubeflow/pipelines/blob/84f2daa50b9586e058d694e7582c5f28e6dbfcbf/backend/src/apiserver/archive/log.go#L273-L318) checks each line for several formats. For this fixture the [writer](https://github.com/kubeflow/pipelines/blob/84f2daa50b9586e058d694e7582c5f28e6dbfcbf/backend/src/apiserver/archive/log.go#L385-L394) separately writes content and newline. Profile parsing and bounded write batching independently while preserving normalization, first-byte delivery, cancellation and error behavior. Endpoint timings cannot establish a cause.

Run `python3 analyze.py` in this directory to verify the raw timings and regenerate hosts.csv. The summary columns give direct then API values, the API/direct completion ratio, number of runners with slower API completion, maximums and count of reads at least 30 seconds long. Raw records contain timing, counters and digests only.
