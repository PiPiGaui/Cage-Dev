//go:build !windows

package workbench

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The production SSH/PTY path with a disposable local test SSH server. The
// phone never receives or uses an ordinary desktop terminal ID.
func TestMobileShellScopeCWDAndReconnect(t *testing.T) {
	s := testServer(t)
	s.ready = true
	project, err := filepath.EvalSymlinks(settledTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	s.preferences.Workspace = project
	if err := writePrivate(filepath.Join(s.profile, "environment.json"), map[string]string{"directory": project}); err != nil {
		t.Fatal(err)
	}
	testHome := settledTempDir(t)
	mobileTestSSH(t, s, testHome, []string{"HOME=" + testHome, "PATH=/usr/bin:/bin", "TERM=xterm-256color"})
	if err := os.Mkdir(filepath.Join(project, "child"), 0700); err != nil {
		t.Fatal(err)
	}

	ctx, release := context.WithCancel(context.Background())
	defer release()
	aCtx, unpairA := context.WithCancel(ctx)
	defer unpairA()
	a := &phoneSlot{record: phoneRecord{ID: strings.Repeat("a", 24)}, lifetime: aCtx, roomCtx: aCtx, roomProof: "a-phone", serving: unpairA, shells: newPhoneShellGroup(aCtx, &s.terminals)}
	b := &phoneSlot{record: phoneRecord{ID: strings.Repeat("b", 24)}, lifetime: ctx, roomCtx: ctx, roomProof: "b-phone", shells: newPhoneShellGroup(ctx, &s.terminals)}
	s.phones.slots = []*phoneSlot{a, b}
	t.Cleanup(s.terminals.close)
	call := func(slot *phoneSlot, body phoneShellRequest, code int) []byte {
		t.Helper()
		raw, _ := json.Marshal(body)
		w := phoneRequestForTest(t, s, "POST", "/api/mobile/cli/shell", string(raw), slot.roomProof)
		if w.Code != code {
			t.Fatalf("%s: got %d, want %d (%s)", body.Action, w.Code, code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	id := uuid.NewString()
	msg := phoneShellRequest{Action: "create", Workspace: project, ID: id}
	msg.Workspace = testHome
	call(a, msg, 403)
	msg.Workspace = project
	call(a, msg, 200)
	call(a, msg, 200)
	result := call(a, phoneShellRequest{Action: "list", Workspace: project}, 200)
	var listing struct {
		Shells []phoneShellSummary `json:"shells"`
	}
	if json.Unmarshal(result, &listing) != nil || len(listing.Shells) != 1 {
		t.Fatalf("duplicate PTY created: %s", result)
	}
	msg.Action = "read"
	call(b, msg, 404)
	msg.Action = "input"
	msg.Seq = 1
	msg.Data = "cd child\r"
	call(a, msg, 200)
	msg.Seq = 2
	msg.Data = "pwd > cwd-test.txt; printf 'done\\n' >> runs.txt\r"
	call(a, msg, 200)
	call(a, msg, 200) // retry after a lost acknowledgement
	bad := msg
	bad.Data = "echo changed\r"
	call(a, bad, 409)
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) {
		runs, _ := os.ReadFile(filepath.Join(project, "child", "runs.txt"))
		if string(runs) == "done\n" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cwd, err := os.ReadFile(filepath.Join(project, "child", "cwd-test.txt"))
	if err != nil || strings.TrimSpace(string(cwd)) != filepath.Join(project, "child") {
		t.Fatalf("first cd not preserved: %q %v", cwd, err)
	}
	if runs, _ := os.ReadFile(filepath.Join(project, "child", "runs.txt")); string(runs) != "done\n" {
		t.Fatal("shell command duplicated or undelivered")
	}
	// A new authenticated room for the same device retains its own shell.
	a.roomProof = "a-reconnected"
	msg.Action = "read"
	result = call(a, msg, 200)
	var frame phoneShellOutput
	if json.Unmarshal(result, &frame) != nil || len(frame.Data) == 0 || frame.Seq != 2 {
		t.Fatalf("lost output on reconnect: %s", result)
	}
	ptyID := a.shells.entries[id].pty.id
	w := desktopRequestForTest(s, "DELETE", "/api/mobile-pair?id="+a.record.ID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("unpair: %d %s", w.Code, w.Body.String())
	}
	call(a, msg, http.StatusForbidden)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.shells.mu.Lock()
		done := a.shells.entries == nil
		a.shells.mu.Unlock()
		if done && s.terminals.get(ptyID) == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("unpair did not close phone's PTY")
}
