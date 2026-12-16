// Copyright 2026 The Kubeflow Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
// http://www.apache.org/licenses/LICENSE-2.0
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package resource

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLogLookupQueue(t *testing.T) {
	t.Setenv("LOG_LOOKUP_WAIT_MS", "25")
	t.Setenv("LOG_LOOKUP_QUEUE", "1")
	synctest.Test(t, func(t *testing.T) {
		r := &ResourceManager{}
		r.SetLogPoolBudget(2)
		require.Equal(t, 1, cap(r.logLookups))
		require.Equal(t, 1, cap(r.logWaiters))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, r.reserveLogLookup(ctx), context.Canceled)
		require.Empty(t, r.logLookups)

		require.NoError(t, r.reserveLogLookup(t.Context()))
		wait := func(ctx context.Context) <-chan error {
			result := make(chan error, 1)
			go func() { result <- r.reserveLogLookup(ctx) }()
			synctest.Wait()
			require.Len(t, r.logWaiters, 1)
			return result
		}
		ctx, cancel = context.WithCancel(t.Context())
		blocked := wait(ctx)
		start := time.Now()
		require.ErrorIs(t, r.reserveLogLookup(t.Context()), ErrLogCapacity)
		cancel()
		require.ErrorIs(t, <-blocked, context.Canceled)
		require.Zero(t, time.Since(start))
		require.Empty(t, r.logWaiters)
		require.Len(t, r.logLookups, 1)

		short, stop := context.WithTimeout(t.Context(), 3*time.Millisecond)
		defer stop()
		require.ErrorIs(t, r.reserveLogLookup(short), context.DeadlineExceeded)
		require.Equal(t, 3*time.Millisecond, time.Since(start))
		start = time.Now()
		require.ErrorIs(t, r.reserveLogLookup(t.Context()), ErrLogCapacity)
		require.Equal(t, 25*time.Millisecond, time.Since(start))
		require.Empty(t, r.logWaiters)

		blocked = wait(t.Context())
		r.releaseLogLookup()
		require.NoError(t, <-blocked)
		require.Empty(t, r.logWaiters)
		require.Len(t, r.logLookups, 1)
		r.releaseLogLookup()
		require.Empty(t, r.logLookups)
	})
}

func TestLogLookupQueueDisabled(t *testing.T) {
	t.Setenv("LOG_LOOKUP_WAIT_MS", "0")
	t.Setenv("LOG_LOOKUP_QUEUE", "8")
	r := &ResourceManager{logLookups: make(chan struct{}, maxLogLookups)}
	r.SetLogPoolBudget(0)
	require.Nil(t, r.logWaiters)
	for range maxLogLookups {
		require.NoError(t, r.reserveLogLookup(t.Context()))
	}
	require.ErrorIs(t, r.reserveLogLookup(t.Context()), ErrLogCapacity)
}
