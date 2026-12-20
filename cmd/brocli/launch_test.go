package main

import (
	"context"
	"errors"
	"roblox-cli/internal/accounts"
	"roblox-cli/internal/browser"
	"testing"
	"testing/synctest"
)

func TestLowPowerDefault(t *testing.T) {
	for _, tc := range []struct {
		flags []string
		want  bool
	}{
		{nil, true},
		{[]string{"--user"}, true},
		{[]string{"--headed"}, false},
		{[]string{"--full-speed"}, false},
	} {
		cfg, err := parseArgs(append(tc.flags, "123", "accounts.token"))
		if err != nil || cfg.lowPower != tc.want {
			t.Errorf("%v: lowPower = %v, err = %v", tc.flags, cfg.lowPower, err)
		}
	}
}

func TestStartupSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan struct{}, 20)
		proceed := make(chan bool)
		done := make(chan error, 1)
		go func() {
			done <- launchAll(ctx, make([]accounts.Account, 20), func(ctx context.Context, _ string, _ browser.Session, ready func()) error {
				started <- struct{}{}
				select {
				case success := <-proceed:
					if !success {
						return errors.New("startup failed")
					}
					ready()
					<-ctx.Done()
				case <-ctx.Done():
				}
				return nil
			})
		}()
		for want := 2; want <= 4; want++ {
			synctest.Wait()
			if len(started) != want {
				t.Fatalf("started %d, want %d", len(started), want)
			}
			if want < 4 {
				proceed <- (want == 2)
			}
		}
		cancel()
		if err := <-done; err == nil || err.Error() != "1 of 20 browser sessions failed" || len(started) != 4 {
			t.Fatalf("started %d, err = %v", len(started), err)
		}
	})
}
