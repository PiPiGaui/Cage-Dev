package workbench

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sylvinus/agent-vm/internal/desktop"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestHostApprovalAvailableToPairedPhonesAndDecidedOnce(t *testing.T) {
	s := testServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	aProof, bProof := "qa-channel-a", "qa-channel-b"
	aCtx, unpairA := context.WithCancel(ctx)
	defer unpairA()
	phone := &phoneSlot{roomCtx: aCtx, roomProof: aProof, record: phoneRecord{ID: newPhoneID()}}
	second := &phoneSlot{roomCtx: ctx, roomProof: bProof, record: phoneRecord{ID: newPhoneID()}}
	s.phones.slots = []*phoneSlot{phone, second}
	// Existing installations can contain a stale (or incomplete) permissions file.
	if err := os.WriteFile(filepath.Join(s.profile, "phone-host-powers.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	result := make(chan desktop.Scope, 1)
	go func() {
		v, ok := s.offerHostPrompt(ctx, remoteApprovalPrompt{Kind: "tool", Tool: "read_status", Plugin: "example"}, func(c context.Context) (desktop.Scope, bool) { close(started); <-c.Done(); return desktop.Deny, false })
		if ok {
			result <- v
		}
	}()
	<-started
	fetch := func(proof, b string, code int) []byte {
		t.Helper()
		w := phoneRequestForTest(t, s, "POST", "/api/mobile/cli/host-approval", b, proof)
		if w.Code != code {
			t.Fatalf("got %d want %d", w.Code, code)
		}
		return w.Body.Bytes()
	}
	var listing struct{ Pending []struct{ ID string } }
	if err := json.Unmarshal(fetch(aProof, `{"action":"list"}`, 200), &listing); err != nil || len(listing.Pending) != 1 {
		t.Fatal("pending request missing")
	}
	id := listing.Pending[0].ID
	// A plugin without verified project attribution cannot receive a persistent project approval.
	fetch(aProof, fmt.Sprintf(`{"action":"reply","scope":"project","id":%q}`, id), 400)
	once := fmt.Sprintf(`{"action":"reply","scope":"once","id":%q}`, id)
	unpairA()
	fetch(aProof, once, http.StatusForbidden)
	fetch(bProof, once, http.StatusOK)
	if got := <-result; got != desktop.Once {
		t.Fatal("unexpected decision")
	}
	fetch(bProof, once, http.StatusConflict)
}

func TestPairedPhoneCanManagePluginsWithoutHostPowers(t *testing.T) {
	s := testServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	phone := &phoneSlot{roomCtx: ctx, roomProof: "qaphone", record: phoneRecord{ID: newPhoneID()}}
	s.phones.slots = []*phoneSlot{phone}
	get := func(path, action string) *httptest.ResponseRecorder {
		return phoneRequestForTest(t, s, "POST", "/api/mobile/cli/"+path, action, phone.roomProof)
	}
	w := get("host-plugins", `{"action":"list"}`)
	var v struct{ Manage, Approve bool }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || !v.Manage || !v.Approve {
		t.Fatalf("paired listing: %d", w.Code)
	}
	// Same mutation used by the local UI, exercised against a built-in plugin.
	if w = get("host-plugins", `{"action":"toggle","plugin":"commands","enabled":false}`); w.Code != 200 {
		t.Fatalf("toggle: %d %s", w.Code, w.Body.String())
	}
	// Reject at the action validator rather than a separate device grant.
	if runtime.GOOS == "darwin" {
		if w = get("usb-devices", `{"action":"invalid"}`); w.Code != 400 {
			t.Fatalf("USB after pairing: %d", w.Code)
		}
	}
	s.account.lock()
	if w = get("host-plugins", `{"action":"list"}`); w.Code != http.StatusLocked {
		t.Fatalf("locked phone: %d", w.Code)
	}
}

func TestLockCancelsOutstandingPhoneApproval(t *testing.T) {
	s := testServer(t)
	room, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.phones.slots = []*phoneSlot{{roomCtx: room, roomProof: "paired-room", record: phoneRecord{ID: newPhoneID()}}}
	ctx, end := context.WithTimeout(context.Background(), 3*time.Second)
	defer end()
	opened := make(chan struct{})
	done := make(chan bool, 1)
	go func() {
		_, ok := s.offerHostPrompt(ctx, remoteApprovalPrompt{Kind: "tool", Tool: "example"}, func(ctx context.Context) (desktop.Scope, bool) {
			close(opened)
			<-ctx.Done()
			return desktop.Deny, false
		})
		done <- ok
	}()
	<-opened
	s.account.lock()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("lock must not approve the in-flight request")
		}
	case <-time.After(time.Second):
		t.Fatal("old approval survived account lock")
	}
}
