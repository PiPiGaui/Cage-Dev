//go:build !windows

package workbench

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/sylvinus/agent-vm/internal/mobilelink"
)

func TestPhoneControlsForDetachedGuest(t *testing.T) {
	s, id, project := metadataFixture(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mobileTestSSH(t, s, home, []string{"HOME=" + home, "PATH=/usr/bin:/bin:/usr/local/bin"})
	rec, err := s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	rec.Connection = uuid.NewString()
	rec.GuestConfig, rec.GuestWorkspace = home, guestPath(project)
	if err := writePrivate(mobileRecordPath(s.profile, id), rec); err != nil {
		t.Fatal(err)
	}
	delete(s.terminals.sessions, rec.TerminalID)
	helper := filepath.Join(home, ".local/share/cage/cli-channel-code", cliChannelDigest()+".py")
	if err := os.MkdirAll(filepath.Dir(helper), 0700); err != nil {
		t.Fatal(err)
	}
	// Stop at the actual guest ownership check. A refusal there must keep
	// the old settings, even when the phone has the valid live binding.
	code := `import json,sys
r=json.load(sys.stdin)
if sys.argv[1]=="view":
 print(json.dumps(dict(cli_id=r["cli_id"],workspace=` + strconv.Quote(rec.GuestWorkspace) + `,connection=r["connection"],config=r["config"],running=True,can_send=True,has_history=True)))
elif sys.argv[1]=="controls-fence":
 print(json.dumps({"error":"guest approval pending"}))
else: sys.exit(3)
`
	if err := os.WriteFile(helper, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	epoch, _ := s.account.access()
	slot := &phoneSlot{roomCtx: epoch, roomProof: randomToken(), record: phoneRecord{ID: newPhoneID()}}
	s.phones.slots = []*phoneSlot{slot}
	for _, tc := range []struct{ terminal, connection, owner, want string }{
		{rec.TerminalID, "", "", "guest approval pending"},
		{rec.TerminalID, "", rec.Connection, "guest approval pending"},
		{rec.TerminalID, "", uuid.NewString(), "终端与当前会话的绑定已变化"},
		{"", rec.Connection, "", "guest approval pending"},
		{rec.TerminalID, uuid.NewString(), "", "终端连接已更新"},
		{"previous-terminal", "", "", "终端连接已更新"},
	} {
		delete(s.terminals.sessions, rec.TerminalID)
		if tc.owner != "" {
			s.terminals.sessions[rec.TerminalID] = &terminalSession{
				closed: true, kind: "claude", sharedID: id, workspace: project, connectionID: tc.owner,
			}
		}
		body, _ := json.Marshal(map[string]any{"terminal_id": tc.terminal, "settings_connection": tc.connection, "settings": map[string]string{"effort": "high"}})
		r := httptest.NewRequest("POST", "/api/mobile/cli/sessions/"+id+"/controls", strings.NewReader(string(body)))
		r.SetPathValue("id", id)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(mobilelink.PhoneRoomHeader, slot.roomProof)
		w := httptest.NewRecorder()
		s.mobileSessionControls(w, r.WithContext(context.WithValue(r.Context(), accountEpochKey{}, epoch)))
		if w.Code != 409 || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatalf("got %d %s, wanted %s", w.Code, w.Body.String(), tc.want)
		}
	}
	stored, err := s.mobileCLI.record(s.profile, id)
	if err != nil || stored.PreferredControls.Effort != "" || stored.Connection != rec.Connection {
		t.Fatalf("refused request modified current settings or binding: %v", err)
	}
}

func TestNewTerminalBindingSurvivesOldGuestView(t *testing.T) {
	s, id, _ := metadataFixture(t)
	rec, err := s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	rec.Connection, rec.TerminalRunning = uuid.NewString(), true
	owner := s.terminals.get(rec.TerminalID)
	owner.closed, owner.connectionID = false, rec.Connection
	old := terminalConversation{Connection: uuid.NewString()}
	if !s.awaitingGuestConnection(rec, old) || s.awaitingGuestConnection(rec, terminalConversation{Connection: rec.Connection}) {
		t.Fatal("stale guest discovery replaced the published binding or a current observation was ignored")
	}
	old.Running = true
	if s.awaitingGuestConnection(rec, old) {
		t.Fatal("a live conflicting guest must be inspected")
	}
	owner.closed, old.Running = true, false
	if s.awaitingGuestConnection(rec, old) {
		t.Fatal("ended PTY kept the conversation stuck in startup")
	}
}

func TestSessionUltracodePreference(t *testing.T) {
	previous := sessionControlValues{Effort: "max", Ultracode: "on"}
	for _, tc := range []struct{ input, saved string }{{"", "on"}, {"inherit", ""}, {"off", "off"}, {"on", "on"}} {
		next := sessionControlValues{Effort: "max", Permission: "bypassPermissions", Ultracode: tc.input}
		if !next.validPreferences() || next.withPrevious(previous).Ultracode != tc.saved {
			t.Errorf("unexpected ultracode preference for %q", tc.input)
		}
	}
	if (sessionControlValues{Effort: "ultra"}).validPreferences() || (sessionControlValues{Ultracode: "max"}).validPreferences() {
		t.Error("invalid effort/workflow combination accepted")
	}
}
