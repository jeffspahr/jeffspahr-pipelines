#!/usr/bin/env bash
# Copyright 2026 The Kubeflow Authors
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail
export ARCHIVE="$1/runtime-base-images/runtime-base-images.tar" CLUSTER="$2"
nohup bash -euo pipefail > "$RUNNER_TEMP/runtime-load.log" 2>&1 <<'LOAD' &
trap 'echo $? > "$RUNNER_TEMP/runtime-load.status.tmp"; mv "$RUNNER_TEMP/runtime-load.status.tmp" "$RUNNER_TEMP/runtime-load.status"' EXIT
test -s "$ARCHIVE" || { echo "::error::Runtime archive missing: $ARCHIVE"; exit 1; }
source .github/resources/scripts/helper-functions.sh
retry 3 10 kind --name "$CLUSTER" load image-archive "$ARCHIVE"
verify_runtime_base_images_in_kind .github/resources/runtime-base-images.txt "$CLUSTER"
rm "$ARCHIVE"
LOAD
