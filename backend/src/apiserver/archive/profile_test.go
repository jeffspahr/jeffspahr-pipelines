// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
package archive

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func BenchmarkArchiveParse(b *testing.B) {
	for _, fast := range []bool{false, true} {
		name := "baseline"
		if fast {
			name = "fast"
		}
		b.Run(name, func(b *testing.B) {
			data := bytes.Repeat([]byte("past-a-10-"+strings.Repeat(" ", 501)+"\n"), 2048)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				if err := copyArchive(bytes.NewReader(data), io.Discard, ExtractLogOptions{LogFormat: LogFormatText}, fast, false); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestArchiveVariants(t *testing.T) {
	data := []byte(strings.Repeat("ordinary text\n\n123\r\n2025-01-02T11:22:33Z message\ninvalid stdout F message\ninvalid\tstderr\tP\tmore\n  {\"log\":\"hello\"}\n{\"message\":\"one stdout F two\"}\ntrue\n\xff\n", 400) + "last line")
	for _, format := range []LogFormat{LogFormatText, LogFormatJSON} {
		for _, timestamps := range []bool{false, true} {
			opts := ExtractLogOptions{LogFormat: format, Timestamps: timestamps}
			var want bytes.Buffer
			if err := copyArchive(bytes.NewReader(data), &want, opts, false, false); err != nil {
				t.Fatal(err)
			}
			for _, v := range [][2]bool{{true, false}, {false, true}, {true, true}} {
				var got bytes.Buffer
				if err := copyArchive(bytes.NewReader(data), &got, opts, v[0], v[1]); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(want.Bytes(), got.Bytes()) {
					t.Fatalf("different output: %v %v", opts, v)
				}
			}
		}
	}
}

type failSecond struct{ calls int }

func (w *failSecond) Write(p []byte) (int, error) {
	w.calls++
	if w.calls == 1 {
		return len(p), nil
	}
	return 0, errors.New("closed")
}

func TestArchiveFlushFailure(t *testing.T) {
	for _, n := range []int{1, 10000} {
		dst := new(failSecond)
		err := copyArchive(strings.NewReader("first\n"+strings.Repeat("next\n", n)), dst, ExtractLogOptions{LogFormat: LogFormatText}, true, true)
		if err == nil || dst.calls != 2 {
			t.Fatalf("lost write failure: %v %d", err, dst.calls)
		}
	}
}
