package mobilelink

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSavedFailureStageUsesOnlyObservedBoundaries(t *testing.T) {
	ctx := context.Background()
	lookup := strings.Repeat("A", 43)
	for _, code := range []int{http.StatusNotFound, http.StatusConflict} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		if code == http.StatusNotFound {
			_, err := LookupRoom(ctx, s.URL, lookup)
			if SavedFailureStage(err) != "room_unavailable" || !errors.Is(err, ErrNoInvitation) {
				t.Fatalf("ambiguous unavailable room: %v", err)
			}
		}
		_, err := join(ctx, s.URL, lookup, "client", lookup)
		s.Close()
		if SavedFailureStage(err) != "room_unavailable" || !Retryable(err) {
			t.Fatalf("room retired before join: %v", err)
		}
	}
	expired, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	stopped, stop := context.WithCancel(ctx)
	stop()
	for _, tc := range []struct {
		err       error
		want      string
		retryable bool
	}{
		{relayNetworkError(ctx, errors.New("network error")), "relay_unreachable", true},
		{relayNetworkError(expired, context.DeadlineExceeded), "relay_unreachable", true},
		{relayNetworkError(ctx, &tls.CertificateVerificationError{}), "unverified", false},
		{relayNetworkError(stopped, context.Canceled), "", false},
		{relayHTTPError(http.StatusServiceUnavailable, true), "", true},
		{errors.New("unclassified"), "", false},
	} {
		if got := SavedFailureStage(tc.err); got != tc.want || Retryable(tc.err) != tc.retryable {
			t.Errorf("stage %q retryable %v, want %q %v", got, Retryable(tc.err), tc.want, tc.retryable)
		}
	}
}
