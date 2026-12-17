# Archived log parsing benchmark

Run from the repo root with the benchmark source saved outside the checkout.
Use the same overlay on base fdf5ae244 and PR head 34c8fb2b1.
The text fixture repeats each record 2,048 times and sends output to io.Discard.

```sh
fixture=/absolute/path/to/bench_test.go.txt
overlay=$(mktemp)
printf '{"Replace":{"%s/backend/src/apiserver/archive/bench_test.go":"%s"}}\n' "$PWD" "$fixture" > "$overlay"
go test -mod=readonly -overlay="$overlay" ./backend/src/apiserver/archive -run '^$' -bench '^BenchmarkArchiveRecord$' -benchtime=300ms -count=3
```
