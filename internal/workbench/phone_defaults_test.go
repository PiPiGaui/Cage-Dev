package workbench

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/sylvinus/agent-vm/internal/mobilelink"
)

func TestMobileDefaultNeverMovesData(t *testing.T) {
	a, b := "111111111111111111111111", "222222222222222222222222"
	l := claudeAccountList{Accounts: []claudeAccount{{ID: a, DesktopInstanceID: "default"}, {ID: b, DesktopInstanceID: b}}}
	if l.mobileDesktopTarget() != "default" {
		t.Fatal("legacy selection")
	}
	l.PhoneDefaultDesktop = b
	if l.mobileDesktopTarget() != b || l.desktopOwner("default").ID != a {
		t.Fatal("selection changed bindings")
	}
	if !l.deleteDesktop("default") || l.mobileDesktopTarget() != b {
		t.Fatal("deleting default lost phone selection")
	}
	l.PhoneDefaultDesktop = "default"
	if l.mobileDesktopTarget() != b {
		t.Fatal("sole remaining instance should be reachable")
	}
}

// Drive the desktop selector and the paired phone's ordinary open endpoint.
// Only the guest capture response is simulated.
func testPairedNumberedDesktop(t *testing.T, ctx context.Context, s *Server, phone *mobilelink.Client) {
	const numbered = "222222222222222222222222"
	original, err := s.loadClaudeAccounts()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.saveClaudeAccounts(original); err != nil {
			t.Error(err)
		}
	})
	records := claudeAccountList{Accounts: []claudeAccount{
		{ID: strings.Repeat("1", 24), Label: "first", Number: 1, DesktopInstanceID: "default"},
		{ID: numbered, Label: "second", Number: 2, DesktopInstanceID: numbered},
	}}
	if err := s.saveClaudeAccounts(records); err != nil {
		t.Fatal(err)
	}
	set := request(s, "POST", "/api/desktop-instances/"+numbered+"/default", s.origin, "{}", true)
	if set.Code != http.StatusOK {
		t.Fatalf("desktop selector: %d %s", set.Code, set.Body)
	}
	saved, err := s.loadClaudeAccounts()
	originalDefault := saved.desktopOwner("default")
	if err != nil || saved.mobileDesktopTarget() != numbered || originalDefault == nil || originalDefault.Number != 1 {
		t.Fatal("numbered selection or native desktop binding was lost")
	}
	var acknowledge atomic.Bool
	guest := browserClientForTest(t, s, browserTransport(func(r *http.Request) (*http.Response, error) {
		text := "{}"
		switch r.URL.Path {
		case "/phone-desktop/open":
			var in phoneSurfaceInput
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.DesktopInstance != numbered {
				t.Errorf("phone opened unexpected desktop: %+v %v", in, err)
			}
			if acknowledge.Load() {
				text = fmt.Sprintf(`{"id":%q,"desktop_instance":%q}`, in.ID, numbered)
			}
		case "/phone-desktop/frame":
			text = `{"document":"second-instance-test","image":"dGVzdA=="}`
		case "/phone-desktop/close":
		default:
			t.Errorf("unexpected guest route %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(text))}, nil
	}))
	prior := s.browserControl
	s.browserControl = guest
	defer func() { guest.close(); s.browserControl = prior }()
	id := uuid.NewString()
	open := []byte(fmt.Sprintf(`{"id":%q,"width":390,"height":640}`, id))
	call := func(method, path string, body []byte, want int) string {
		t.Helper()
		reply, err := phone.Do(ctx, method, "/api/mobile/desktop/"+path, body)
		if err != nil || reply.Status != want {
			t.Fatalf("%s: expected %d, got %d (%v): %s", path, want, reply.Status, err, reply.Body)
		}
		return string(reply.Body)
	}
	call("POST", "open", open, http.StatusUpgradeRequired)
	acknowledge.Store(true)
	call("POST", "open", open, http.StatusOK)
	if frame := call("GET", id+"/frame", nil, http.StatusOK); !strings.Contains(frame, "second-instance-test") {
		t.Fatal("phone did not receive the numbered desktop fixture")
	}
	call("POST", id+"/close", []byte("{}"), http.StatusOK)
}
