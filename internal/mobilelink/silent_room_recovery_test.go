package mobilelink_test

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/sylvinus/agent-vm/internal/mobilelink"
	"github.com/sylvinus/agent-vm/internal/remotelink"
)

// A carrier or VPN can discard its NAT mapping without forwarding the phone's
// FIN. Keep the relay side of this loopback proxy open after the phone leaves.
func phonePathWithoutFIN(t *testing.T, relayURL string) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	upstream, err := net.Dial("tcp", strings.TrimPrefix(relayURL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = upstream.Close() })
	go func() {
		phone, err := ln.Accept()
		if err != nil {
			return
		}
		defer phone.Close()
		go func() { _, _ = io.Copy(upstream, phone) }()
		_, _ = io.Copy(phone, upstream)
	}()
	return "http://" + ln.Addr().String()
}

func TestPhoneHandoffReleasesSilentRoom(t *testing.T) {
	if testing.Short() {
		t.Skip("exercises real idle and ping timeouts")
	}
	f := newFixture(t)
	phone, err := remotelink.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	lookup := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("h", 32)))
	admin := strings.Repeat("t", 64)
	serve := func() (string, string, <-chan error) {
		t.Helper()
		r, e := mobilelink.CreateDiscoverableRoom(ctx, f.base, admin, lookup)
		if e != nil {
			t.Fatal(e)
		}
		done := make(chan error, 1)
		go func() { done <- mobilelink.ServeHost(ctx, f.base, r.ID, r.HostToken, f.identity, phone.Pin, f.backend) }()
		return r.ID, r.ClientToken, done
	}
	read := func(id, token, via string) *mobilelink.Client {
		t.Helper()
		link, e := mobilelink.ConnectClient(ctx, via, id, token, phone, f.identity.Pin)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { _ = link.Close() })
		reply, e := link.Do(ctx, "GET", "/api/mobile/cli/projects", nil)
		if e != nil || reply.Status != 200 {
			t.Fatalf("paired read: reply=%v error=%v", reply, e)
		}
		return link
	}
	id, token, retired := serve()
	oldPath := read(id, token, phonePathWithoutFIN(t, f.base))
	started := time.Now()
	_ = oldPath.Close()
	if _, e := mobilelink.LookupRoom(ctx, f.base, lookup); !errors.Is(e, mobilelink.ErrNoInvitation) {
		t.Fatalf("a fresh path must not displace the old authenticated session: %v", e)
	}
	select {
	case <-retired:
	case <-time.After(32 * time.Second):
		t.Fatal("quiet phone still occupied its pairing after the liveness window")
	}
	// ServeConn can return just before the relay notices the Mac's close.
	for {
		next, e := mobilelink.CreateDiscoverableRoom(ctx, f.base, admin, lookup)
		if e == nil {
			go func() {
				_ = mobilelink.ServeHost(ctx, f.base, next.ID, next.HostToken, f.identity, phone.Pin, f.backend)
			}()
			read(next.ID, next.ClientToken, f.base)
			break
		}
		if !mobilelink.Retryable(e) || ctx.Err() != nil {
			t.Fatal(e)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("new path initially unavailable; authenticated read on the same pairing recovered in %s", time.Since(started).Round(time.Millisecond))
}
