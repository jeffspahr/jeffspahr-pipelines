// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	authz "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/flowcontrol"
)

// Confirm that the generated client carries the trace through the limiter
// and transport, and that waiting for a token is excluded from the latter.
func TestReviewTiming(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"apiVersion":"authorization.k8s.io/v1","kind":"SubjectAccessReview","status":{"allowed":true}}`)
	}))
	defer server.Close()
	limiter := timedBucket{flowcontrol.NewTokenBucketRateLimiter(5, 1)}
	config := &rest.Config{Host: server.URL, RateLimiter: limiter}
	config.Wrap(func(rt http.RoundTripper) http.RoundTripper { return timedTransport{rt} })
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	if !limiter.TryAccept() {
		t.Fatal("empty bucket")
	}
	timing := &ReviewTiming{}
	ctx := context.WithValue(context.Background(), ReviewKey{}, timing)
	start := time.Now()
	review, err := client.AuthorizationV1().SubjectAccessReviews().Create(ctx, &authz.SubjectAccessReview{}, metav1.CreateOptions{})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if !review.Status.Allowed || timing.Count != 1 || timing.Rate != 5 || timing.Wait < 150*time.Millisecond || timing.Transport < 5*time.Millisecond || timing.Wait+timing.Transport > elapsed {
		t.Fatalf("elapsed %s timing %+v", elapsed, timing)
	}
	t.Logf("elapsed %s, limiter %s, transport %s", elapsed, timing.Wait, timing.Transport)
}
