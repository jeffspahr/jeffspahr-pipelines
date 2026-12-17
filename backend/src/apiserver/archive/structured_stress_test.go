// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0

package archive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"io"
	"strings"
	"testing"
)

func TestStructuredArchiveParity(t *testing.T) {
	data := []byte(strings.Repeat("2026-12-10T00:00:00Z stderr F café\n"+
		"2026-12-10T00:00:00.123Z timestamped\n"+
		"  {\"log\":\"escaped \\n message\",\"timestamp\":\"2026-12-10T00:00:00Z\"}\n"+
		"{\"level\":\"info\",\"message\":\"embedded stdout F text\"}\n"+
		"plain \ttext\r\n\n", 2048) + "no final newline")
	var gz, tgz bytes.Buffer
	z := gzip.NewWriter(&gz)
	if _, err := z.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	z = gzip.NewWriter(&tgz)
	tw := tar.NewWriter(z)
	if err := tw.WriteHeader(&tar.Header{Name: "main.log", Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	for _, opts := range []ExtractLogOptions{{LogFormat: LogFormatText}, {LogFormat: LogFormatText, Timestamps: true}, {LogFormat: LogFormatJSON}} {
		want := sha256.New()
		if err := copyRecords(bytes.NewReader(data), want, opts, false, false, false); err != nil {
			t.Fatal(err)
		}
		for name, src := range map[string][]byte{"raw": data, "gzip": gz.Bytes(), "tar.gz": tgz.Bytes()} {
			for _, optimized := range []bool{false, true} {
				got := sha256.New()
				err := copyRecords(bytes.NewReader(src), got, opts, optimized, optimized, optimized)
				if err != nil || !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
					t.Fatalf("format %v, %s optimized %t: mismatch or error %v", opts, name, optimized, err)
				}
			}
		}
	}
	for _, optimized := range []bool{false, true} {
		for _, src := range [][]byte{gz.Bytes()[:gz.Len()-5], tgz.Bytes()[:tgz.Len()/2]} {
			if err := copyRecords(bytes.NewReader(src), io.Discard, ExtractLogOptions{LogFormat: LogFormatText}, optimized, optimized, optimized); err == nil {
				t.Fatal("truncated input succeeded")
			}
		}
	}
}
