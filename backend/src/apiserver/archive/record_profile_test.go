// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
package archive

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func BenchmarkStructured(b *testing.B) {
	stamp := "2026-12-10T00:00:00Z"
	msg := "a-0-café-" + strings.Repeat("x", 501)
	for _, c := range []struct{ name, line string }{
		{"Docker", `{"log": "a-0-caf\u00e9-` + strings.Repeat("x", 501) + `", "timestamp": "` + stamp + `"}`},
		{"CRI", stamp + " stderr F " + msg},
		{"Kube", stamp + " " + msg},
		{"App", `{"msg":"stdout F ` + strings.Repeat("y", 492) + `"}`},
		{"Plain", msg},
	} {
		b.Run(c.name, func(b *testing.B) {
			data := bytes.Repeat([]byte(c.line+"\n"), 2048)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				if err := copyRecords(bytes.NewReader(data), io.Discard, ExtractLogOptions{LogFormat: LogFormatText}, true, true, true); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestRecordFallbackParity(t *testing.T) {
	var input bytes.Buffer
	for _, stamp := range []string{"2026-12-10T00:00:00Z", "2026-12-10T00:00:00.333+03:00", "2026-12-10T", "2026-12-10Tx\tmore", "2026-1x-10Tbad", "2026-12-10Tx", "invalid"} {
		for _, sep := range []string{" ", "\t", " stdout F ", " stderr P ", " stdout Z ", "\tstdout\tF\t", " stdout F  ", " stderr P prefix stdout F "} {
			for _, msg := range []string{"", "a", "\xff", " stdout F nested", "\tstderr P tail", "{\"log\":\"msg\"}"} {
				input.WriteString(stamp + sep + msg + "\n")
			}
		}
	}
	input.WriteString("null\n[]\n{\"log\":null}\n{\"log\":false}\n{\"log\":\"x\",\"timestamp\":\"bad\"}\n{\"value\":\"embedded stdout F here\"}\n")
	for _, opts := range []ExtractLogOptions{{LogFormat: LogFormatText}, {LogFormat: LogFormatText, Timestamps: true}, {LogFormat: LogFormatJSON}} {
		var want, got bytes.Buffer
		if err := copyRecords(bytes.NewReader(input.Bytes()), &want, opts, false, false, false); err != nil {
			t.Fatal(err)
		}
		if err := copyRecords(bytes.NewReader(input.Bytes()), &got, opts, true, true, true); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(want.Bytes(), got.Bytes()) {
			t.Fatalf("output changed for %v", opts)
		}
	}
}
