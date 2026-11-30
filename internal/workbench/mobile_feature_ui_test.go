//go:build !windows

package workbench

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/sylvinus/agent-vm/internal/mobilelink"
)

type fixturePhoneClient struct {
	t     *testing.T
	s     *Server
	proof string
}

func (c fixturePhoneClient) Do(ctx context.Context, method, path string, body []byte) (*mobilelink.Reply, error) {
	w := phoneRequestForTest(c.t, c.s, method, path, string(body), c.proof)
	return &mobilelink.Reply{Status: w.Code, ContentType: w.Header().Get("Content-Type"), Body: w.Body.Bytes()}, nil
}

// Optional local fixture with no production profile, pairing records or projects.
// Only user-selected test files enter the tempdir. Browser launch/pairing codes are private.
func TestDevMobileInteractiveUI(t *testing.T) {
	dir := os.Getenv("CAGE_DEV_QA_UI_DIR")
	if dir == "" {
		t.Skip("requires private test driver directory")
	}
	st, e := os.Stat(dir)
	if e != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		t.Fatal("invalid handoff folder")
	}
	s := testServer(t)
	s.ready = true
	s.preferences.Keyboard = "mac"
	project, err := filepath.EvalSymlinks(settledTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	s.preferences.Workspace = project
	if e := writePrivate(filepath.Join(s.profile, "projects.json"), map[string]any{"paths": []string{project}}); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(project, "notes.md"), []byte("# Notes\n\nfirst line\n"), 0600); e != nil {
		t.Fatal(e)
	}
	view, e := s.mobileCLI.create(s.profile, project, uuid.NewString())
	if e != nil {
		t.Fatal(e)
	}
	rec, e := s.mobileCLI.record(s.profile, view.ID)
	if e != nil {
		t.Fatal(e)
	}
	rec.Title = "QA 会话"
	rec.Turns = []mobileTurn{{ID: uuid.NewString(), Prompt: "test", Text: "查看 [文档](notes.md)\n\n```bash\npwd\n```", Status: "completed"}}
	rec.changed()
	if e = writePrivate(mobileRecordPath(s.profile, rec.ID), rec); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	slot := &phoneSlot{record: phoneRecord{ID: newPhoneID(), Seed: []byte(randomToken())}, lifetime: ctx, roomCtx: ctx, roomProof: randomToken()}
	s.phones.slots = []*phoneSlot{slot}
	server := httptest.NewUnstartedServer(s.handler())
	s.origin = "http://" + server.Listener.Addr().String()
	server.Start()
	defer server.Close()
	assets := os.Getenv("CAGE_DEV_QA_MOBILE_ASSETS")
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	origin := "http://" + l.Addr().String()
	ui, entry, e := mobilelink.NewBrowser(origin, assets, fixturePhoneClient{t, s, slot.roomProof})
	if e != nil {
		t.Fatal(e)
	}
	defer ui.Close()
	httpServer := &http.Server{Handler: ui}
	go httpServer.Serve(l)
	defer httpServer.Close()
	if e = os.WriteFile(filepath.Join(dir, "launch"), []byte(entry), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "target"), []byte(project), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "session"), []byte(rec.ID), 0600); e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(filepath.Join(dir, "relay-input.json")); e == nil {
		var relay struct{ Admin, Relay string }
		if json.Unmarshal(b, &relay) != nil {
			t.Fatal("bad private QA settings")
		}
		os.Remove(filepath.Join(dir, "relay-input.json"))
		if !strings.HasPrefix(relay.Relay, "https://") {
			t.Fatal("TLS required")
		}
		s.preferences.MobileRelay = relay.Relay
		defer s.stopPhone()
		for t0 := time.Now(); time.Since(t0) < 6*time.Minute; time.Sleep(200 * time.Millisecond) {
			if _, e = os.Stat(filepath.Join(dir, "issue")); e != nil {
				continue
			}
			os.Remove(filepath.Join(dir, "issue"))
			body, _ := json.Marshal(relay)
			w := desktopRequestForTest(s, "POST", "/api/mobile-pair", body)
			if w.Code != 200 {
				t.Fatal("room creation failed", w.Code)
			}
			var inv struct{ Manual string }
			if json.Unmarshal(w.Body.Bytes(), &inv) != nil || !strings.HasPrefix(inv.Manual, "CAGE-") {
				t.Fatal("no new invite")
			}
			if e = os.WriteFile(filepath.Join(dir, "manual"), []byte(inv.Manual), 0600); e != nil {
				t.Fatal(e)
			}
			break
		}
	}
	for t0 := time.Now(); time.Since(t0) < 8*time.Minute; time.Sleep(300 * time.Millisecond) {
		if _, e = os.Stat(filepath.Join(dir, "done")); e == nil {
			return
		}
	}
	t.Fatal("QA driver did not finish")
}
