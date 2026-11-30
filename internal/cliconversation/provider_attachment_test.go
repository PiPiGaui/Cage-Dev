package cliconversation

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNativeContentPreservesUserMessage(t *testing.T) {
	turn := Turn{RequestID: testSessionID, Prompt: " 给我看原文\n", Attachments: []Attachment{
		{Name: "sheet.txt", MIMEType: "text/plain", Data: []byte("A\tB")},
		{Name: "figure.png", MIMEType: "image/png", Data: []byte{0, 1, 255}},
	}}
	raw, err := json.Marshal(turn.userMessage())
	if err != nil {
		t.Fatal(err)
	}
	var msg struct {
		UUID    string
		Message struct {
			Content []struct {
				Type, Text, Title string
				Source            struct{ Type, MediaType, Data string }
			}
		}
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatal(err)
	}
	p := msg.Message.Content
	if msg.UUID != turn.RequestID || len(p) != 3 || p[0].Text != turn.Prompt || p[1].Type != "document" || p[1].Title != "sheet.txt" || p[1].Source.Type != "text" || p[1].Source.Data != "A\tB" || p[2].Type != "image" || p[2].Source.Data != base64.StdEncoding.EncodeToString(turn.Attachments[1].Data) {
		t.Fatal("user text, attachment order, or native content changed")
	}
}

func TestSupervisedNativePDFStreamsAcrossFrameLimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("guest supervisor needs POSIX pipes")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("requires python3 for guest supervisor")
	}
	supervisor, err := filepath.Abs("../workbench/mobile_cli_supervisor.py")
	if err != nil {
		t.Fatal(err)
	}
	// This child plays Claude's stdin protocol, including the permission
	// initialization handshake. The actual Cage guest supervisor runs unchanged.
	const child = `
import base64, json, sys
def emit(**v): print(json.dumps(v), flush=True)
approval = sys.argv[1]=="approval"
if approval:
    first=json.loads(sys.stdin.readline())
    assert first["type"]=="control_request"
    emit(type="control_response",response={"subtype":"success","request_id":first["request_id"]})
user=json.loads(sys.stdin.readline())
items=user["message"]["content"]
assert len(items)==1 and items[0]["type"]=="document" and items[0]["title"]=="fixture.pdf"
assert items[0]["source"]["media_type"]=="application/pdf" and items[0]["source"]["type"]=="base64"
assert base64.b64decode(items[0]["source"]["data"])==b"%PDF-"+b"f"*825000
assert user["uuid"]==sys.argv[2]
if not approval: assert not sys.stdin.read(1)
emit(type="system",subtype="init",session_id=user["session_id"])
emit(type="result",subtype="success",session_id=user["session_id"],result="intact")
if approval: assert not sys.stdin.read(1)
`
	for _, mode := range []string{"approval", "unattended"} {
		t.Run(mode, func(t *testing.T) {
			project := t.TempDir()
			runner := Runner{SupervisedStdin: true, Command: func(ctx context.Context, _ string, args []string) (*exec.Cmd, error) {
				if strings.Contains(strings.Join(args, " "), "fixture.pdf") {
					t.Fatal("filename entered args")
				}
				return exec.CommandContext(ctx, python, "-I", supervisor, project, python, "-I", "-c", child, mode, testSessionID), nil
			}}
			if mode == "approval" {
				runner.Approve = func(context.Context, PermissionRequest) bool { return false }
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			turn := Turn{Workspace: project, SessionID: testSessionID, RequestID: testSessionID,
				Attachments: []Attachment{{Name: "fixture.pdf", MIMEType: "application/pdf", Data: append([]byte("%PDF-"), bytes.Repeat([]byte{'f'}, 825000)...)}},
			}
			reply, err := runner.Run(ctx, turn, nil)
			if err != nil || reply.Text != "intact" {
				t.Fatalf("%v, %+v", err, reply)
			}
		})
	}
}
