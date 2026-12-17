// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
package archive

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func BenchmarkStructured(b *testing.B) {
	structured := os.Getenv("KFP_ARCHIVE_EXPERIMENT") == "structured"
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
				if err := copyRecords(bytes.NewReader(data), io.Discard, ExtractLogOptions{LogFormat: LogFormatText}, true, true, structured); err != nil {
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

// Compare the shortcut with the original expression ordering, including
// invalid UTF-8, partial CRI markers and malformed time prefixes.
func FuzzTimestampRecord(f *testing.F) {
	for _, payload := range []string{"stderr F value", "stdout P one stderr F two", "\t", "\xff", "stdout F ", "plain", "stdout\tP\tmore"} {
		f.Add("00:00:00Z", payload)
	}
	f.Fuzz(func(t *testing.T, clock, payload string) {
		if len(clock) > 100 || len(payload) > 2048 || strings.ContainsAny(clock+payload, "\n") {
			t.Skip()
		}
		line := []byte("2026-12-10T" + clock + " " + payload)
		stamp, msg := timestampRecord(line)
		if stamp == nil {
			return
		}
		var wantStamp, wantMsg []byte
		if m := crioLogPrefixExp.FindSubmatch(line); len(m) == 4 {
			wantStamp, wantMsg = m[1], m[3]
		} else if m := k8sLogPrefixExp.FindSubmatch(line); len(m) == 3 {
			wantStamp, wantMsg = m[1], m[2]
		}
		if !bytes.Equal(stamp, wantStamp) || !bytes.Equal(msg, wantMsg) {
			t.Fatalf("prefix mismatch %q", line)
		}
	})
}
