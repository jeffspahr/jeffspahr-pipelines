// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0

package resource

import (
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kubeflow/pipelines/backend/src/apiserver/archive"
	"github.com/kubeflow/pipelines/backend/src/apiserver/storage"
)

type stalledArchiveStore struct {
	storage.ObjectStore
	blocked chan struct{}
	closed  atomic.Int32
}

type stalledArchiveReader struct {
	ctx context.Context
	*strings.Reader
	store *stalledArchiveStore
}

func (s *stalledArchiveStore) GetFileReader(ctx context.Context, _ string) (io.ReadCloser, error) {
	return &stalledArchiveReader{ctx, strings.NewReader(strings.Repeat("first line\n", 4096)), s}, nil
}

func (r *stalledArchiveReader) Read(p []byte) (int, error) {
	if r.Len() > 0 {
		return r.Reader.Read(p)
	}
	r.store.blocked <- struct{}{}
	<-r.ctx.Done()
	return 0, r.ctx.Err()
}

func (r *stalledArchiveReader) Close() error { r.store.closed.Add(1); return nil }

func TestConcurrentStalledArchiveCancellation(t *testing.T) {
	const n = 12
	s := &stalledArchiveStore{blocked: make(chan struct{}, n)}
	m := &ResourceManager{objectStore: s, logArchive: archive.NewLogArchive("/logs", "main.log")}
	manifest := testWorkflow.ToStringForStore()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, n)
	for range n {
		go func() { done <- m.readRunLogFromArchive(ctx, manifest, "node-id", io.Discard) }()
	}
	for range n {
		select {
		case <-s.blocked:
		case err := <-done:
			t.Fatalf("ended before stall: %v", err)
		case <-ctx.Done():
			t.Fatal("readers did not stall")
		}
	}
	start := time.Now()
	cancel()
	deadline := time.After(time.Second)
	for range n {
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), context.Canceled.Error()) {
				t.Fatalf("unexpected result: %v", err)
			}
		case <-deadline:
			t.Fatal("stalled archive reads did not drain")
		}
	}
	if s.closed.Load() != n {
		t.Fatalf("closed %d readers", s.closed.Load())
	}
	t.Logf("%d stalled readers closed in %s", n, time.Since(start))
}
