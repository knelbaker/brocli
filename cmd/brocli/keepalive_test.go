package main

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestKeepGameActive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var count atomic.Int32
		go keepGameActive(ctx, func(context.Context) { count.Add(1) })
		synctest.Wait()
		for i := 0; i < 2; i++ {
			time.Sleep(15*time.Minute - time.Second)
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
		time.Sleep(15 * time.Minute)
		synctest.Wait()
		if clicks := int(count.Load()); clicks != 2 {
			t.Fatal("clicked after session ended")
		}
	})
}
