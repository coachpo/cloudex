package agentlink

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

func TestReadySyncRetriesOnHealthyObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var ready ReadySync
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		attempts := 0
		sync := func() error {
			attempts++
			if attempts == 1 || attempts == 3 {
				return errors.New("temporary key delivery failure")
			}
			return nil
		}
		observe := func(healthy bool, want int) {
			t.Helper()
			ready.Observe(ctx, healthy, sync)
			synctest.Wait()
			if attempts != want {
				t.Fatalf("healthy=%t: got %d attempts, want %d", healthy, attempts, want)
			}
		}
		observe(true, 1)
		observe(true, 2) // Same healthy connection; a reconnect is not needed.
		observe(true, 2)
		observe(false, 2)
		observe(true, 3)
		observe(false, 3)
		cancel()
		observe(true, 3)
		ready.Wait()
	})
}

func TestReadySyncCoalescesHealthTransitionsDuringAnAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var ready ReadySync
		release := make(chan struct{})
		attempts := 0
		sync := func() error {
			attempts++
			if attempts == 1 {
				<-release
			}
			return nil
		}
		observe := func(healthy bool, want int) {
			t.Helper()
			ready.Observe(t.Context(), healthy, sync)
			synctest.Wait()
			if attempts != want {
				t.Fatalf("healthy=%t: got %d attempts, want %d", healthy, attempts, want)
			}
		}
		defer func() {
			// A failed assertion must unblock the first attempt as well.
			select {
			case <-release:
			default:
				close(release)
			}
		}()
		observe(true, 1)
		for range 3 {
			observe(false, 1)
			observe(true, 1)
		}
		close(release)
		synctest.Wait()
		observe(true, 2)
		observe(true, 2)
	})
}
