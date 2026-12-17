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
	"sync/atomic"
	"time"

	"github.com/kubeflow/pipelines/backend/src/common/util"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const (
	logRenewAfter    = 10 * time.Second
	logLeaseDuration = 15 * time.Second
)

// ErrLogLeaseExpired is never a missing source. A failed renewal must not
// trigger a retry against another log source.
var ErrLogLeaseExpired = errors.New("run log access could not be renewed")

// LogAccess binds admission and renewals to the original readLog decision.
type LogAccess struct {
	Namespace      string
	workflow, user string
}

type logSource struct {
	podUID     types.UID
	archiveKey string
	imported   bool
}

type logLease struct {
	access       LogAccess
	namespaceUID types.UID
	// Source selection can race renewal during a slow open or archive fallback.
	source atomic.Pointer[logSource]
}

type logLeaseKey struct{}

func streamLease(ctx context.Context) *logLease {
	lease, _ := ctx.Value(logLeaseKey{}).(*logLease)
	return lease
}

func (r *ResourceManager) logNamespaceUID(ctx context.Context, namespace string) (types.UID, error) {
	ns, err := r.k8sCoreClient.GetClientSet().CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil {
		return "", util.NewUnavailableServerError(err, "Cannot verify log namespace identity")
	}
	if ns == nil || ns.UID == "" || ns.DeletionTimestamp != nil {
		return "", ErrLogLeaseExpired
	}
	return ns.UID, nil
}

// StartLogLease keeps multi-user reads authorized independently of data flow.
// Call stop before releasing admission slots or returning the response writer.
func (r *ResourceManager) StartLogLease(ctx context.Context, access LogAccess, runID, nodeID string, started time.Time) (context.Context, func(), error) {
	initial, cancel := context.WithDeadline(ctx, started.Add(logLeaseDuration))
	uid, err := r.logNamespaceUID(initial, access.Namespace)
	cancel()
	if err != nil {
		return ctx, nil, err
	}
	if !time.Now().Before(started.Add(logLeaseDuration)) {
		return ctx, nil, ErrLogLeaseExpired
	}
	lease := &logLease{access: access, namespaceUID: uid}
	stream, revoke := context.WithCancelCause(context.WithValue(ctx, logLeaseKey{}, lease))
	monitor, stop := context.WithCancel(stream)
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitorLogLease(monitor, started, func(check context.Context) bool {
			return r.renewLogAccess(check, lease, runID, nodeID)
		}, func() { revoke(ErrLogLeaseExpired) })
	}()
	return stream, func() {
		stop()
		<-done
	}, nil
}

func monitorLogLease(ctx context.Context, started time.Time, renew func(context.Context) bool, revoke func()) {
	for {
		timer := time.NewTimer(time.Until(started.Add(logRenewAfter)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		deadline := started.Add(logLeaseDuration)
		check, cancel := context.WithDeadline(ctx, deadline)
		// Interrupt the stream even if a reviewer is still unwinding.
		expire := context.AfterFunc(check, func() {
			if check.Err() == context.DeadlineExceeded {
				revoke()
			}
		})
		// Charge review time against the next lease, not the previous one.
		started = time.Now()
		ok := renew(check)
		expire()
		cancel()
		if ctx.Err() != nil {
			return
		}
		if !ok || !time.Now().Before(deadline) {
			revoke()
			return
		}
	}
}

func (r *ResourceManager) renewLogAccess(ctx context.Context, lease *logLease, runID, nodeID string) bool {
	// The original admission remains charged until the stream exits.
	access, err := r.AuthorizeRunLog(ctx, runID, func(user string) bool { return user == lease.access.user })
	if err != nil || access != lease.access {
		return false
	}
	uid, err := r.logNamespaceUID(ctx, access.Namespace)
	if err != nil || uid != lease.namespaceUID {
		return false
	}
	source := lease.source.Load()
	if source == nil {
		return false
	}
	run, err := r.getLogRun(ctx, runID)
	if err != nil || run.K8SName != access.workflow || (run.ImportedFrom != "") != source.imported {
		return false
	}
	identity, err := r.runLogArchiveContext(ctx, run)
	if err != nil || identity.Namespace != access.Namespace {
		return false
	}
	if source.podUID != "" {
		pod, err := r.k8sCoreClient.PodClient(access.Namespace).Get(ctx, nodeID, metav1.GetOptions{})
		return err == nil && pod != nil && pod.UID == source.podUID && pod.Labels[util.LabelKeyWorkflowRunId] == runID
	}
	spec, err := util.NewExecutionSpecJSON(util.CurrentExecutionType(), []byte(run.WorkflowRuntimeManifest))
	if err != nil {
		return false
	}
	key, err := scopedArchiveKey(spec, nodeID, identity)
	return err == nil && key == source.archiveKey
}
