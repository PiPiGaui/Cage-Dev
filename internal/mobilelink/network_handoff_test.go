package mobilelink_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sylvinus/agent-vm/internal/mobilelink"
	"github.com/sylvinus/agent-vm/internal/mobilelink/nativeclient"
)

func TestSavedAttemptCancelsUnresponsiveInitialLookup(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	lookupStarted := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(lookupStarted)
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, err := nativeclient.OpenSavedContext(ctx, server.URL, strings.Repeat("A", 43), "", device{key})
		finished <- err
	}()
	select {
	case <-lookupStarted:
	case <-time.After(time.Second):
		t.Fatal("directory request never started")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected a canceled attempt, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("initial dialing was not interrupted")
	}
}

func TestNetworkChangedRecoversAuthenticatedReadInOriginalWebView(t *testing.T) {
	f := newFixture(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	d := device{key}
	pin, err := nativeclient.Fingerprint(d)
	if err != nil {
		t.Fatal(err)
	}
	admin := strings.Repeat("t", 64)
	lookup := strings.Repeat("A", 43)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	// The ordinary host registers a fresh one-use transport room after
	// the phone closes its old route. It reuses both authenticated pins.
	served := make(chan error, 1)
	go func() {
		for i := 0; i < 2; i++ {
			room, err := mobilelink.CreateDiscoverableRoom(ctx, f.base, admin, lookup)
			for err != nil && mobilelink.Retryable(err) && ctx.Err() == nil {
				time.Sleep(10 * time.Millisecond)
				room, err = mobilelink.CreateDiscoverableRoom(ctx, f.base, admin, lookup)
			}
			if err != nil {
				served <- err
				return
			}
			if err = mobilelink.ServeHost(ctx, f.base, room.ID, room.HostToken, f.identity, pin, f.backend); err != nil {
				served <- err
				return
			}
		}
		served <- nil
	}()
	openCtx, finishOpen := context.WithCancel(ctx)
	client, err := nativeclient.OpenSavedContext(openCtx, f.base, lookup, f.identity.Pin, d)
	finishOpen() // Canceling a completed attempt must not end the client.
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mobile.html"), []byte("handoff"), 0600); err != nil {
		t.Fatal(err)
	}
	launch, err := client.StartUI(dir)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := url.Parse(launch)
	if err != nil {
		t.Fatal(err)
	}
	origin := entry.Scheme + "://" + entry.Host
	req, err := http.NewRequest(http.MethodPost, origin+"/link-session", strings.NewReader(`{"token":"`+entry.Fragment+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	cookies := resp.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected private WebView session, status %d", resp.StatusCode)
	}
	read := func() {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/mobile/cli/projects", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(cookies[0])
		reply, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer reply.Body.Close()
		body, err := io.ReadAll(reply.Body)
		if err != nil || reply.StatusCode != http.StatusOK || !strings.Contains(string(body), "projects") {
			t.Fatalf("authenticated read failed: status %d, %v", reply.StatusCode, err)
		}
	}
	read()
	client.NetworkChanged()
	read()
	if c := f.upstream.Load(); c != 2 {
		t.Fatalf("handoff replayed or injected an application operation, got %d", c)
	}
	_ = client.Close()
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("host did not complete two authenticated rooms")
	}
}
