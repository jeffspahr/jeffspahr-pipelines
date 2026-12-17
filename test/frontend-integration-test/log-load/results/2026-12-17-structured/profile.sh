#!/usr/bin/env bash
# Copyright 2026 The Kubeflow Authors
# SPDX-License-Identifier: Apache-2.0
# Run at repo root with an empty destination for raw profiles.
set -euo pipefail
out=${1:?output directory}
mkdir -p "$out"
export GOMAXPROCS=2
go test -mod=readonly -c -o "$out/archive.test" ./backend/src/apiserver/archive
for kind in CRI Kube App Docker Plain; do
  for variant in both structured; do
    stem="$out/$variant-$kind"
    KFP_ARCHIVE_EXPERIMENT="$variant" "$out/archive.test" -test.run '^$' \
      -test.bench "^BenchmarkStructured$/^$kind$" -test.benchtime=500ms \
      -test.count=5 -test.cpuprofile="$stem.prof" > "$stem.txt"
    grep -q "^BenchmarkStructured/$kind" "$stem.txt"
    go tool pprof -top -nodecount=25 "$out/archive.test" "$stem.prof" > "$stem.top"
  done
done
