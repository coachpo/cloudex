package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coachpo/cloudex/apps/api/internal/runtime"
)

// Docker can report running before workspace-sshd initializes the credential tmpfs.
func waitForAcceptanceGatewayBoot(ctx context.Context, engine runtime.GatewayCredentialRuntime, spec runtime.Spec, info runtime.Container) error {
	ready, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	checks := time.NewTicker(100 * time.Millisecond)
	defer checks.Stop()
	instance := runtime.GatewayInstance{ContainerID: info.ID, StartedAt: info.StartedAt}
	for {
		_, err := engine.InspectGatewayCredential(ready, spec, instance)
		if err == nil {
			return nil
		}
		select {
		case <-ready.Done():
			return fmt.Errorf("wait for Workspace gateway boot marker: %w (last probe: %v)", ready.Err(), err)
		case <-checks.C:
		}
	}
}

type delayedGatewayBoot struct {
	acceptanceCredential
	readyAt  time.Time
	notReady int
}

func (d *delayedGatewayBoot) InspectGatewayCredential(ctx context.Context, spec runtime.Spec, instance runtime.GatewayInstance) (runtime.GatewayCredentialConfirmation, error) {
	if time.Now().Before(d.readyAt) {
		d.notReady++
		return runtime.GatewayCredentialConfirmation{}, errors.New("boot marker is not initialized")
	}
	return d.acceptanceCredential.InspectGatewayCredential(ctx, spec, instance)
}

func TestAcceptanceGatewayBootWait(t *testing.T) {
	info := runtime.Container{ID: "test-container", State: "running", StartedAt: "2026-01-01T00:00:00Z"}
	spec := runtime.Spec{WorkspaceID: "test-workspace", Generation: 1}
	t.Run("running before gateway init", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			engine := &delayedGatewayBoot{readyAt: time.Now().Add(250 * time.Millisecond)}
			if err := waitForAcceptanceGatewayBoot(t.Context(), engine, spec, info); err != nil {
				t.Fatal(err)
			}
			if engine.notReady == 0 || time.Now().Before(engine.readyAt) {
				t.Fatal("the fixture did not wait for the boot marker")
			}
		})
	})
	t.Run("deadline before gateway init", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			engine := &delayedGatewayBoot{readyAt: time.Now().Add(time.Hour)}
			if err := waitForAcceptanceGatewayBoot(t.Context(), engine, spec, info); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("wait for an absent boot marker = %v, want deadline exceeded", err)
			}
		})
	})
}
