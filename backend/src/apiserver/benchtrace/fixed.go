// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0

// Fork-only Linux/MariaDB experiment for the disposable log fixture.
package benchtrace

import (
	"context"
	"fmt"
	"net"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"time"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/sys/unix"
)

var sampleID = regexp.MustCompile(`^[0-9]{1,2}-([0-9]{1,6})$`)
var marker = regexp.MustCompile(`^SELECT /\*fixed:([0-9]+-[0-9]+)\*/`)

func (t *Trace) Sample() (string, int) {
	if t == nil {
		return "", 0
	}
	m := sampleID.FindStringSubmatch(t.id)
	if m == nil {
		return "", 0
	}
	at, _ := strconv.Atoi(m[1])
	return t.id, at
}

func (t *Trace) Set(name string, value int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.times[name] = value
}

func thread() (int64, int64) {
	var ts unix.Timespec
	var running, waiting int64
	b, err := os.ReadFile("/proc/thread-self/schedstat")
	if err != nil {
		return -1, -1
	}
	if _, err = fmt.Sscan(string(b), &running, &waiting); err != nil {
		return -1, -1
	}
	if unix.ClockGettime(unix.CLOCK_THREAD_CPUTIME_ID, &ts) != nil {
		return -1, -1
	}
	return ts.Nano(), waiting
}

// Lock only alternate seconds. Linux schedstat counts runnable delay, not
// time parked in the Go scheduler or waiting on a socket.
func (t *Trace) Thread() func() {
	id, at := t.Sample()
	if id == "" || at/1000%2 == 0 {
		return func() {}
	}
	runtime.LockOSThread()
	cpu, wait := thread()
	return func() {
		end, delay := thread()
		runtime.UnlockOSThread()
		if cpu >= 0 && end >= cpu && delay >= wait {
			t.Set("cpu", (end-cpu)/1000)
			t.Set("runnable", (delay-wait)/1000)
		}
	}
}

// The fixture uses unencrypted TCP and small, single-packet commands.
// Count elapsed socket reads, including server waits and wakeups. Never
// record query text or row contents. Each connection has one SQL owner.
type wire struct {
	*net.TCPConn
	id           string
	phase        string
	reads, bytes int
	first, rest  time.Duration
}

func init() {
	if os.Getenv("FIXED_STUDY") != "1" {
		return
	}
	mysql.RegisterDialContext("tcp", func(ctx context.Context, addr string) (net.Conn, error) {
		c, err := new(net.Dialer).DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		return &wire{TCPConn: c.(*net.TCPConn)}, nil
	})
}

func (w *wire) Write(b []byte) (int, error) {
	if len(b) >= 5 && b[3] == 0 {
		cmd := b[4]
		if w.id != "" {
			fmt.Printf("WIRE %s %s %d %d %d %d\n", w.id, w.phase, w.reads, w.bytes, w.first.Microseconds(), w.rest.Microseconds())
			w.reads, w.bytes, w.first, w.rest = 0, 0, 0, 0
			if cmd == 23 && w.phase == "prepare" {
				w.phase = "execute"
			} else {
				w.id = ""
			}
		}
		if cmd == 3 || cmd == 22 {
			if m := marker.FindSubmatch(b[5:]); m != nil {
				w.id = string(m[1])
				w.phase = "execute"
				if cmd == 22 {
					w.phase = "prepare"
				}
			}
		}
	}
	return w.TCPConn.Write(b)
}

func (w *wire) Read(b []byte) (int, error) {
	if w.id == "" {
		return w.TCPConn.Read(b)
	}
	start := time.Now()
	n, err := w.TCPConn.Read(b)
	d := time.Since(start)
	if w.reads == 0 {
		w.first = d
	} else {
		w.rest += d
	}
	w.bytes += n
	w.reads++
	return n, err
}
