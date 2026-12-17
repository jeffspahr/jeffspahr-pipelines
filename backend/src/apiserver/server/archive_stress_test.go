// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kubeflow/pipelines/backend/src/apiserver/archive"
)

type observedArchiveWriter struct {
	io.Writer
	pending atomic.Int64
}

func (w *observedArchiveWriter) Write(p []byte) (int, error) {
	w.pending.Store(time.Now().UnixMilli())
	defer w.pending.Store(0)
	return w.Writer.Write(p)
}

func TestArchiveBlockedClients(t *testing.T) {
	const n = 6
	var zipped bytes.Buffer
	z := gzip.NewWriter(&zipped)
	block := []byte(strings.Repeat(strings.Repeat("x", 511)+"\n", 2048))
	for range 100 {
		if _, err := z.Write(block); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	writers := make(chan *observedArchiveWriter, n)
	done := make(chan error, n)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dst := &runLogResponseWriter{ResponseWriter: w, ctx: r.Context(), started: time.Now(), kind: "finite"}
		obs := &observedArchiveWriter{Writer: dst}
		writers <- obs
		err := archive.NewLogArchive("/logs", "main.log").CopyLogFromArchiveReader(bytes.NewReader(zipped.Bytes()), obs, archive.ExtractLogOptions{LogFormat: archive.LogFormatText})
		if dst.stop != nil {
			dst.stop()
		}
		done <- err
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var active []*observedArchiveWriter
	for range n {
		req, err := http.NewRequestWithContext(ctx, "GET", server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatal(res.Status)
		}
		active = append(active, <-writers)
	}
	for {
		blocked := 0
		for _, w := range active {
			if ms := w.pending.Load(); ms != 0 && time.Now().UnixMilli()-ms >= 100 {
				blocked++
			}
		}
		if blocked == n {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("could not establish backpressure")
		case err := <-done:
			t.Fatalf("stream ended before cancellation: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	start := time.Now()
	cancel()
	deadline := time.After(time.Second)
	for range n {
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("canceled copy returned success")
			}
		case <-deadline:
			t.Fatal("blocked writers did not exit")
		}
	}
	t.Logf("%d blocked writers exited in %s", n, time.Since(start))
}
