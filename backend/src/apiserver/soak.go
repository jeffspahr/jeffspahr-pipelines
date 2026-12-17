// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"fmt"
	"github.com/kubeflow/pipelines/backend/src/apiserver/client"
	"os"
	"runtime"
	"time"
)

func init() {
	if os.Getenv("SOAK") != "1" {
		return
	}
	go func() {
		for tick := range time.Tick(time.Second) {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			data, err := os.ReadFile("/proc/self/statm")
			if err != nil {
				panic(err)
			}
			var pages, rss int64
			if _, err := fmt.Sscan(string(data), &pages, &rss); err != nil {
				panic(err)
			}
			client.Cycle("memory %d %d %d %d %d %d\n", tick.UnixMilli(), rss*int64(os.Getpagesize()), m.HeapAlloc, m.HeapInuse, m.NumGC, runtime.NumGoroutine())
		}
	}()
}
