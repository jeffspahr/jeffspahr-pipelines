// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"time"
)

type paced struct {
	io.ReadCloser
	ctx   context.Context
	start time.Time
	bytes int64
}

func (p *paced) Read(b []byte) (int, error) {
	n, err := p.ReadCloser.Read(b)
	p.bytes += int64(n)
	wait := time.Until(p.start.Add(time.Duration(p.bytes) * time.Second / (32 << 20)))
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-p.ctx.Done():
			return 0, p.ctx.Err()
		}
	}
	return n, err
}

func main() {
	u, err := url.Parse("http://" + os.Getenv("STORE") + ":8333")
	if err != nil {
		panic(err)
	}
	remote := os.Getenv("DELAY") == "120"
	proxy := httputil.NewSingleHostReverseProxy(u)
	if remote {
		proxy.ModifyResponse = func(r *http.Response) error {
			if r.Request.Method == "GET" {
				r.Body = &paced{ReadCloser: r.Body, ctx: r.Request.Context(), start: time.Now()}
			}
			return nil
		}
	}
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		if r.Method == "GET" && remote {
			select {
			case <-time.After(120 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		sent := time.Now()
		proxy.ServeHTTP(w, r)
		if r.Method == "GET" {
			fmt.Printf("relay %d %d %d\n", start.UnixMilli(), sent.Sub(start).Milliseconds(), time.Since(start).Milliseconds())
		}
	})
	panic(http.ListenAndServe("127.0.0.1:8333", nil))
}
