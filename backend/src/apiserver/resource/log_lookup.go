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
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/kubeflow/pipelines/backend/src/apiserver/model"
)

const maxLogLookups = 8

// SetLogPoolBudget must be called at startup before the server accepts requests.
// Limit logs to half a bounded pool, retaining one slot on single-connection DBs.
func (r *ResourceManager) SetLogPoolBudget(maxOpen int) {
	// Fork-only experiment. Keep the active SQL budget independent of waiting.
	r.logWaiters, r.logLookupWait = nil, 0
	wait, _ := strconv.Atoi(os.Getenv("LOG_LOOKUP_WAIT_MS"))
	size, _ := strconv.Atoi(os.Getenv("LOG_LOOKUP_QUEUE"))
	if wait > 0 && wait <= 1000 && size > 0 && size <= 32 {
		r.logWaiters = make(chan struct{}, size)
		r.logLookupWait = time.Duration(wait) * time.Millisecond
	}
	if maxOpen > 0 {
		r.logLookups = make(chan struct{}, min(maxLogLookups, max(1, maxOpen/2)))
	}
}

// ErrLogCapacity signals a rejected request, never a missing source.
var ErrLogCapacity = errors.New("log request capacity reached")

// A lookup holds a permit only while accessing SQL. Never keep a permit
// during a Kubernetes request, object read or long-lived follow.
func (r *ResourceManager) acquireLogLookup() bool {
	if r.logLookups == nil {
		return true
	}
	select {
	case r.logLookups <- struct{}{}:
		return true
	default:
		return false
	}
}

// reserveLogLookup waits only after the immediate path is saturated.
// A waiting request holds a queue slot but no SQL connection.
func (r *ResourceManager) reserveLogLookup(ctx context.Context) error {
	start := time.Now()
	outcome := "full"
	defer func() {
		fmt.Printf("QUEUE %d %s %d\n", start.UnixMilli(), outcome, time.Since(start).Microseconds())
	}()
	if err := ctx.Err(); err != nil {
		outcome = "canceled"
		return err
	}
	if r.acquireLogLookup() {
		outcome = "immediate"
		return nil
	}
	select {
	case r.logWaiters <- struct{}{}:
		defer func() { <-r.logWaiters }()
	default:
		return ErrLogCapacity
	}
	timer := time.NewTimer(time.Until(start.Add(r.logLookupWait)))
	defer timer.Stop()
	acquired := false
	select {
	case r.logLookups <- struct{}{}:
		acquired = true
	case <-ctx.Done():
	case <-timer.C:
	}
	// A release can race cancellation or expiry. Never retain the permit
	// or start another query after the waiting budget has expired.
	if err := ctx.Err(); err != nil {
		if acquired {
			r.releaseLogLookup()
		}
		outcome = "canceled"
		return err
	}
	if !acquired || time.Since(start) >= r.logLookupWait {
		if acquired {
			r.releaseLogLookup()
		}
		outcome = "timeout"
		return ErrLogCapacity
	}
	outcome = "queued"
	return nil
}

func (r *ResourceManager) releaseLogLookup() {
	if r.logLookups != nil {
		<-r.logLookups
	}
}

func (r *ResourceManager) getLogRun(ctx context.Context, runID string) (*model.Run, error) {
	if err := r.reserveLogLookup(ctx); err != nil {
		return nil, err
	}
	defer r.releaseLogLookup()
	return r.runStore.GetRunWithoutTasks(ctx, runID)
}

func (r *ResourceManager) logNamespace(ctx context.Context, run *model.Run) (string, error) {
	if !r.IsEmptyNamespace(run.Namespace) {
		return run.Namespace, nil
	}
	if err := r.reserveLogLookup(ctx); err != nil {
		return "", err
	}
	defer r.releaseLogLookup()
	return r.namespaceFromExperiment(ctx, run.ExperimentId)
}

// GetRunLogScope resolves the namespace and workflow for log authorization.
func (r *ResourceManager) GetRunLogScope(ctx context.Context, runID string) (namespace, workflow string, err error) {
	if err := r.reserveLogLookup(ctx); err != nil {
		return "", "", err
	}
	defer r.releaseLogLookup()
	return r.runStore.GetRunLogScope(ctx, runID)
}
