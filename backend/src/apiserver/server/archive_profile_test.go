// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
package server

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Replay the archive writer's calls without scanning input or contacting storage.
func BenchmarkArchiveHTTP(b *testing.B) {
	for _, name := range []string{"baseline", "buffered"} {
		b.Run(name, func(b *testing.B) {
			line := make([]byte, 511)
			newline := []byte{'\n'}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				out := &runLogResponseWriter{ResponseWriter: w, ctx: r.Context(), started: time.Now(), kind: "finite"}
				defer func() {
					if out.stop != nil {
						out.stop()
					}
				}()
				var dst io.Writer = out
				var batch *bufio.Writer
				if name == "buffered" {
					batch = bufio.NewWriterSize(out, 32<<10)
					dst = batch
				}
				for i := 0; i < 2048; i++ {
					if _, err := dst.Write(line); err != nil {
						b.Error(err)
						return
					}
					if _, err := dst.Write(newline); err != nil {
						b.Error(err)
						return
					}
					if i == 0 && batch != nil {
						if err := batch.Flush(); err != nil {
							b.Error(err)
							return
						}
					}
				}
				if batch != nil {
					if err := batch.Flush(); err != nil {
						b.Error(err)
					}
				}
			}))
			defer s.Close()
			b.SetBytes(1 << 20)
			b.ReportAllocs()
			for b.Loop() {
				resp, err := s.Client().Get(s.URL)
				if err != nil {
					b.Fatal(err)
				}
				n, err := io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if err != nil || n != 1<<20 {
					b.Fatal(n, err)
				}
			}
		})
	}
}
