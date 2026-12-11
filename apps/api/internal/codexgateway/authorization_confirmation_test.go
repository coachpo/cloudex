package codexgateway

import (
	"bytes"
	"context"
	"crypto/cipher"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coachpo/cloudex/apps/api/internal/codexupstream"
	"github.com/coachpo/cloudex/apps/api/internal/store"
)

const confirmationOwner = "fixture-admin"

func confirmationToken() codexupstream.Grant {
	return codexupstream.Grant{
		ClientID: codexupstream.CodexClientID, Subject: "fixture-subject", UserID: "fixture-user",
		AccountID: "fixture-workspace", DisplayName: "Original", ExpiresAt: time.Now().Add(time.Hour),
		AccessToken: "fixture-original-access", RefreshToken: "fixture-original-refresh",
	}
}

func readyConfirmation(t *testing.T, s *Service, token codexupstream.Grant, grantID string, device bool) string {
	t.Helper()
	attempt, _, err := s.prepareAuthorization(t.Context(), confirmationOwner, codexupstream.ChannelCodex, grantID)
	if err != nil {
		t.Fatal(err)
	}
	attempt.expires = time.Now().Add(time.Minute)
	if device {
		_, attempt.cancelDevice = context.WithCancel(t.Context())
		t.Cleanup(attempt.cancelDevice)
	}
	if err := s.trackAuthorization(attempt); err != nil {
		t.Fatal(err)
	}
	if err := s.finishAuthorization(attempt, token, nil); err != nil {
		t.Fatal(err)
	}
	return attempt.id
}

func TestConfirmAuthorizationRetriesLocalSave(t *testing.T) {
	for _, tc := range []struct {
		name                string
		device, replacement bool
	}{
		{"browser/add", false, false},
		{"browser/replace", false, true},
		{"device/add", true, false},
		{"device/replace", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, s := testGrantGateway(t, "")
			token := confirmationToken()
			var original store.Grant
			if tc.replacement {
				original = persistTestGrant(t, s, codexupstream.ChannelCodex, token)
			}
			token.DisplayName, token.AccessToken = "Replacement", "fixture-replacement-access"
			id := readyConfirmation(t, s, token, original.ID, tc.device)

			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := s.ConfirmAuthorization(ctx, confirmationOwner, id); !errors.Is(err, context.Canceled) {
				t.Fatalf("aborted save: %v, want context cancellation", err)
			}
			if tc.replacement {
				stored, err := s.Store.Grant(t.Context(), original.ID)
				if err != nil || stored.GrantEpoch != original.GrantEpoch || stored.TokenVersion != original.TokenVersion ||
					stored.DisplayName != original.DisplayName || !bytes.Equal(stored.Credential, original.Credential) {
					t.Fatalf("aborted replacement changed the existing grant: %v", err)
				}
			} else if grants, err := s.Store.Grants(t.Context()); err != nil || len(grants) != 0 {
				t.Fatalf("aborted first save left a grant: %v", err)
			}

			status, err := s.AuthorizationStatus(confirmationOwner, id)
			if err != nil || status.Status != "ready" || status.Identity == nil || status.Identity.Subject != token.Subject {
				t.Errorf("verified identity unavailable for retry: %v", err)
			}
			if _, err := s.ConfirmAuthorization(t.Context(), "other-session", id); !errors.Is(err, store.ErrMissing) {
				t.Errorf("another session could confirm the attempt: %v", err)
			}
			grant, err := s.ConfirmAuthorization(t.Context(), confirmationOwner, id)
			if err != nil || grant.GrantEpoch != original.GrantEpoch+1 || grant.DisplayName != token.DisplayName ||
				tc.replacement && grant.ID != original.ID {
				t.Fatalf("same-session retry did not persist the verified identity: %v", err)
			}
			if _, err := s.ConfirmAuthorization(t.Context(), confirmationOwner, id); !errors.Is(err, store.ErrMissing) {
				t.Fatalf("successful retry did not consume the attempt: %v", err)
			}
		})
	}
}

func TestConfirmAuthorizationConsumesTerminalConflict(t *testing.T) {
	for _, tc := range []struct {
		name, code  string
		replacement bool
	}{
		{"duplicate identity", "grant_exists", false},
		{"stale grant epoch", "authorization_changed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, s := testGrantGateway(t, "")
			token := confirmationToken()
			original := persistTestGrant(t, s, codexupstream.ChannelCodex, token)
			var target string
			if tc.replacement {
				target = original.ID
			}
			id := readyConfirmation(t, s, token, target, false)
			if tc.replacement {
				newer := readyConfirmation(t, s, token, target, false)
				if _, err := s.ConfirmAuthorization(t.Context(), confirmationOwner, newer); err != nil {
					t.Fatal(err)
				}
			}
			_, err := s.ConfirmAuthorization(t.Context(), confirmationOwner, id)
			var conflict *Error
			if !errors.As(err, &conflict) || conflict.Status != http.StatusConflict || conflict.Code != tc.code {
				t.Fatalf("confirmation returned %v, want conflict %q", err, tc.code)
			}
			if _, err := s.ConfirmAuthorization(t.Context(), confirmationOwner, id); !errors.Is(err, store.ErrMissing) {
				t.Fatalf("terminal conflict did not consume the attempt: %v", err)
			}
		})
	}
}

func TestConfirmAuthorizationConsumesCommitBeforeReadback(t *testing.T) {
	_, s := testGrantGateway(t, "")
	token := confirmationToken()
	original := persistTestGrant(t, s, codexupstream.ChannelCodex, token)
	admission := installedTestAdmission(t, s, original, "confirmation-readback")
	t.Cleanup(admission.Release)
	token.DisplayName = "Replacement"
	id := readyConfirmation(t, s, token, original.ID, false)

	// Committing a replacement cancels an admission on the original grant,
	// letting the response readback fail deterministically after the write.
	if _, err := s.ConfirmAuthorization(admission.Context, confirmationOwner, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("confirmation readback returned %v, want context cancellation", err)
	}
	stored, err := s.Store.Grant(t.Context(), original.ID)
	if err != nil || stored.GrantEpoch != original.GrantEpoch+1 || stored.DisplayName != token.DisplayName {
		t.Fatalf("replacement was not committed: %v", err)
	}
	if _, err := s.ConfirmAuthorization(t.Context(), confirmationOwner, id); !errors.Is(err, store.ErrMissing) {
		t.Fatalf("committed attempt could be retried: %v", err)
	}
}

type stagedConfirmationSeal struct {
	cipher.AEAD
	staged  atomic.Bool
	entered chan struct{}
	proceed chan struct{}
}

func (s *stagedConfirmationSeal) Seal(dst, nonce, plaintext, additionalData []byte) []byte {
	if s.staged.CompareAndSwap(false, true) {
		close(s.entered)
		<-s.proceed
	}
	return s.AEAD.Seal(dst, nonce, plaintext, additionalData)
}

func TestConfirmAuthorizationFencesConcurrentSaveAndDeviceCancel(t *testing.T) {
	_, s := testGrantGateway(t, "")
	token := confirmationToken()
	id := readyConfirmation(t, s, token, "", true)
	seal := &stagedConfirmationSeal{AEAD: s.key, entered: make(chan struct{}), proceed: make(chan struct{})}
	s.key = seal
	release := sync.OnceFunc(func() { close(seal.proceed) })
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	defer release()

	done := make(chan error, 1)
	go func() {
		_, err := s.ConfirmAuthorization(ctx, confirmationOwner, id)
		done <- err
	}()
	select {
	case <-seal.entered:
	case err := <-done:
		t.Fatalf("original confirmation exited before staging the save: %v", err)
	case <-ctx.Done():
		t.Fatal("original confirmation did not reach the staged save")
	}

	type outcome struct {
		name string
		err  error
	}
	competing := make(chan outcome, 2)
	go func() {
		_, err := s.ConfirmAuthorization(ctx, confirmationOwner, id)
		competing <- outcome{"duplicate confirmation", err}
	}()
	go func() {
		competing <- outcome{"device cancellation", s.CancelDeviceAuthorization(confirmationOwner, id)}
	}()
	for range 2 {
		select {
		case result := <-competing:
			var conflict *Error
			if !errors.As(result.err, &conflict) || conflict.Status != http.StatusConflict || conflict.Code != "authorization_confirming" {
				t.Errorf("%s returned %v, want an in-progress conflict", result.name, result.err)
			}
		case <-ctx.Done():
			t.Fatal("a competing request did not return while the original save was staged")
		}
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("original confirmation failed: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("original confirmation did not finish after releasing the staged save")
	}
	grants, err := s.Store.Grants(ctx)
	if err != nil || len(grants) != 1 || grants[0].Subject != token.Subject {
		t.Fatalf("confirmation did not persist exactly one grant: %v", err)
	}
}
