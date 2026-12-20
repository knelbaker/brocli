package browser

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type clickRecorder struct {
	nopReporter
	mu   sync.Mutex
	next time.Time
}

func (r *clickRecorder) ScheduleClick(next time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next = next
}

func (r *clickRecorder) left() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.next.Sub(time.Now())
}

func TestKeepGameActive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var count atomic.Int32
		r := &clickRecorder{}
		go keepGameActive(ctx, r, func(context.Context) { count.Add(1) })
		synctest.Wait()
		for i := 0; i < 2; i++ {
			if got := r.left(); got != keepaliveInterval {
				t.Fatalf("next click in %v, want %v", got, keepaliveInterval)
			}
			time.Sleep(keepaliveInterval - time.Second)
			synctest.Wait()
			if clicks := int(count.Load()); clicks != i {
				t.Fatalf("got %d clicks before interval %d ended", clicks, i+1)
			}
			time.Sleep(time.Second)
			synctest.Wait()
			if clicks := int(count.Load()); clicks != i+1 {
				t.Fatalf("got %d clicks after %d intervals", clicks, i+1)
			}
		}
		cancel()
		synctest.Wait()
		time.Sleep(keepaliveInterval)
		synctest.Wait()
		if clicks := int(count.Load()); clicks != 2 {
			t.Fatal("clicked after session ended")
		}
	})
}
