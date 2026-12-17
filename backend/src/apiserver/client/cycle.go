// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"fmt"
	"k8s.io/client-go/util/flowcontrol"
	"net/http"
	"os"
	"time"
)

var cycleFile = func() *os.File {
	if os.Getenv("SOAK") != "1" {
		return nil
	}
	f, err := os.Create("/tmp/cycles.txt")
	if err != nil {
		panic(err)
	}
	return f
}()

func Cycle(format string, args ...any) {
	if cycleFile != nil {
		fmt.Fprintf(cycleFile, format, args...)
	}
}

type ReviewKey struct{}
type ReviewTiming struct {
	Wait, Transport time.Duration
	Count           int
	Rate            float32
}
type timedBucket struct{ flowcontrol.RateLimiter }

func (b timedBucket) Wait(ctx context.Context) error {
	start := time.Now()
	err := b.RateLimiter.Wait(ctx)
	if t, ok := ctx.Value(ReviewKey{}).(*ReviewTiming); ok {
		t.Wait += time.Since(start)
		t.Count++
		t.Rate = b.QPS()
	}
	return err
}

type timedTransport struct{ http.RoundTripper }

func (tr timedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	res, err := tr.RoundTripper.RoundTrip(req)
	if t, ok := req.Context().Value(ReviewKey{}).(*ReviewTiming); ok {
		t.Transport += time.Since(start)
	}
	return res, err
}
