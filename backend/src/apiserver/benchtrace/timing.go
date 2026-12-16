// Fork-only benchmark probes. Only synthetic requests carry a probe id.
package benchtrace

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"google.golang.org/grpc/metadata"
)

type key struct{}
type Trace struct {
	id    string
	mu    sync.Mutex
	times map[string]int64
}

func Begin(ctx context.Context) (context.Context, func()) {
	ids := metadata.ValueFromIncomingContext(ctx, "x-probe-id")
	if len(ids) == 0 {
		return ctx, func() {}
	}
	t := &Trace{id: ids[0], times: make(map[string]int64)}
	ctx = context.WithValue(ctx, key{}, t)
	start := time.Now()
	return ctx, func() {
		duration := time.Since(start).Microseconds()
		t.mu.Lock()
		defer t.mu.Unlock()
		t.times["rpc"] = duration
		data, _ := json.Marshal(t.times)
		fmt.Printf("STAGES %s %s\n", ids[0], data)
	}
}
func From(ctx context.Context) *Trace { t, _ := ctx.Value(key{}).(*Trace); return t }
func (t *Trace) Span(stage string) func() {
	if t == nil {
		return func() {}
	}
	start := time.Now()
	return func() {
		d := time.Since(start).Microseconds()
		t.mu.Lock()
		t.times[stage] += d
		t.mu.Unlock()
	}
}
