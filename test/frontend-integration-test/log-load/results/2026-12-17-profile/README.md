# Archive parsing and response writes

[Experiment](https://github.com/jeffspahr/jeffspahr-pipelines/commit/b7d73b0698d4659b07460bd9e01879cc56116eee) · [Eight passing jobs](https://github.com/jeffspahr/jeffspahr-pipelines/actions/runs/50077195443)

For numbered plain-text archives the dominant cost was regular expression matching. Avoiding unnecessary parsing brought completion close to the direct UI reader. Batching the output then reduced 100 MiB completion times a further 16 to 17 percent. Preserve API streaming as the baseline. The experimental selector is for this fork only.

## Independent measurements

Median of 24 one-second Go benchmark measurements per case on eight Linux runners. Each operation processes 1 MiB of synthetic 512-byte lines. The parser benchmark includes scanning and formatting to io.Discard. The HTTP benchmark replays the original content and newline writes on an in-process loopback server with the real finite log response writer. It includes the draining client and excludes parsing, storage and Node. The results are independent and should not be added to estimate end-to-end latency.

| Measurement | Original ms/MiB | Changed ms/MiB | Original allocations | Changed allocations |
| --- | ---: | ---: | ---: | ---: |
| Parse with plain-text shortcut | 60.076 | 0.233 | 45,062 | 4,100 |
| HTTP with 32 KiB batching | 2.549 | 0.632 | 586 | 109 |

In the original parser profiles, cumulative time under Go regexp backtracking ranged from 92.75% to 96.24% of CPU samples. The shortcut still sends potential wrappers, stream markers and timestamp prefixes through the original parser. The buffered variant flushes the first line to the underlying writer, batches subsequent writes and reports final flush failures. This does not force a network flush.

## Archive completion

Mean runner p95 in ms. Each of four runners per mode tested all variants in rotating order against the same fixture. Each cell uses 20 reads per runner after one warmup. The API baseline used the original parsing and writing behavior in the experiment binary.

| Mode | MiB | Direct UI | API baseline | Buffer only | Fast parser only | Both |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Standalone | 1 | 27.69 | 73.97 | 74.16 | 17.54 | 11.58 |
| Standalone | 10 | 60.78 | 659.00 | 627.59 | 60.50 | 51.14 |
| Standalone | 100 | 361.32 | 6364.76 | 6097.18 | 358.20 | 297.78 |
| Multi-user | 1 | 26.54 | 89.88 | 89.52 | 19.54 | 13.88 |
| Multi-user | 10 | 81.42 | 781.86 | 748.39 | 70.05 | 57.65 |
| Multi-user | 100 | 389.70 | 7653.77 | 7325.96 | 391.68 | 328.85 |

At 100 MiB the API first-byte p95 changed from 12.62 to 13.16 ms standalone and from 18.71 to 15.54 ms multi-user. Live Pod reads bypass the parser. Their 100 MiB completion p95 moved from 2753 to 2744 ms standalone and 2793 to 2797 ms multi-user.

## Verification and limits

All 3,840 measured transfers and 192 warmups matched the expected HTTP status, byte count and SHA-256 digest. Both tenants used live and imported sources. No transfer exceeded 30 seconds. Archive tests covered existing formats, large lines and compressed input. Additional parity tests compared all four variants on mixed records, text and JSON output, timestamp options and malformed bytes. Write tests checked intermediate and final flush failures.

Performance inputs are deliberately simple. They contain many spaces, no wrappers and no stream markers. The gain will depend on line shape and format. The runs used sequential clients and separate API Pods on shared hosts with 200m requests and two CPU limits. They do not measure browser rendering, production concurrency or revocation during a stalled transfer. Before adoption, test representative compressed and structured logs, cancellation, slow consumers and error propagation with buffered data.

Run `python3 analyze.py` to verify the raw records and rebuild hosts.csv. The summary lists first-byte and completion p95 arrays in milliseconds. Under raw, each runner has CPU profile top tables, microbenchmark results, topology, fixture checksums and request records. The raw binary pprof files were transient.
