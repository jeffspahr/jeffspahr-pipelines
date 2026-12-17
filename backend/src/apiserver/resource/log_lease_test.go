// Copyright 2026 The Kubeflow Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// https://www.apache.org/licenses/LICENSE-2.0
//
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

	"github.com/kubeflow/pipelines/backend/src/apiserver/common"
	"github.com/kubeflow/pipelines/backend/src/common/util"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
)

func TestLogLeaseDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		stream, revoke := context.WithCancel(t.Context())
		defer revoke()
		attempts := 0
		release := make(chan struct{})
		go monitorLogLease(stream, started, func(check context.Context) bool {
			attempts++
			if attempts == 1 {
				time.Sleep(2 * time.Second)
				return true
			}
			// Simulate a reviewer that returns success after its deadline.
			<-release
			return true
		}, revoke)
		time.Sleep(24 * time.Second)
		synctest.Wait()
		require.Equal(t, 2, attempts)
		require.NoError(t, stream.Err())
		time.Sleep(time.Second)
		synctest.Wait()
		require.ErrorIs(t, stream.Err(), context.Canceled)
		close(release)
	})
}

type leaseCore struct{ kubernetes.Interface }

func (c leaseCore) GetClientSet() kubernetes.Interface { return c.Interface }
func (c leaseCore) PodClient(namespace string) coreclient.PodInterface {
	return c.CoreV1().Pods(namespace)
}

func TestLogLeaseSourceBinding(t *testing.T) {
	clients, manager, run := initWithOneTimeRun(t)
	defer clients.Close()
	previous := viper.Get(common.MultiUserMode)
	viper.Set(common.MultiUserMode, true)
	t.Cleanup(func() { viper.Set(common.MultiUserMode, previous) })
	t.Setenv("KFP_LOG_ARCHIVE_KEY_FORMAT", "")
	ctx := multiUserContext()
	const node = "pod-a"
	const manifest = `{"metadata":{"creationTimestamp":"2026-11-12T01:02:03Z"}}`
	_, err := clients.DB().Exec("UPDATE run_details SET Namespace=?, Name=?, WorkflowRuntimeManifest=? WHERE UUID=?", "tenant-a", "flow-a", manifest, run.UUID)
	require.NoError(t, err)
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "tenant-a", UID: "ns-id"}}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: node, Namespace: ns.Name, UID: "pod-id", Labels: map[string]string{util.LabelKeyWorkflowRunId: run.UUID}}}
	core := fake.NewClientset(ns, pod)
	manager.k8sCoreClient = leaseCore{core}
	access, err := manager.AuthorizeRunLog(ctx, run.UUID, func(string) bool { return true })
	require.NoError(t, err)
	lease := &logLease{access: access, namespaceUID: ns.UID}
	valid := func() bool { return manager.renewLogAccess(ctx, lease, run.UUID, node) }
	lease.source.Store(&logSource{podUID: pod.UID})
	require.True(t, valid())
	lease.source.Store(&logSource{podUID: "replaced"})
	require.False(t, valid())
	lease.source.Store(&logSource{podUID: pod.UID})
	pod.Labels[util.LabelKeyWorkflowRunId] = "other"
	_, err = core.CoreV1().Pods(ns.Name).Update(ctx, pod, metav1.UpdateOptions{})
	require.NoError(t, err)
	require.False(t, valid())
	const key = "private-artifacts/tenant-a/flow-a/2026/11/12/pod-a/main.log"
	lease.source.Store(&logSource{archiveKey: key})
	require.True(t, valid())
	lease.source.Store(&logSource{archiveKey: key + ".other"})
	require.False(t, valid())
	lease.source.Store(&logSource{archiveKey: key, imported: true})
	require.False(t, valid())
	_, err = clients.DB().Exec("UPDATE run_details SET ImportedFrom='original' WHERE UUID=?", run.UUID)
	require.NoError(t, err)
	require.True(t, valid())
	lease.namespaceUID = "replaced"
	require.False(t, valid())
	lease.namespaceUID = ns.UID
	lease.access.user = "different"
	require.False(t, valid())
	lease.access = access
	_, err = clients.DB().Exec("UPDATE run_details SET Name='replacement' WHERE UUID=?", run.UUID)
	require.NoError(t, err)
	require.False(t, valid())
}
