package workbench

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestAttachmentReceiptSurvivesCacheExpiryAndTerminalAdoption(t *testing.T) {
	s, id, _ := metadataFixture(t)
	record, err := s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	requestID, fileID := uuid.NewString(), uuid.NewString()
	metadata := attachmentMetadata([]phoneMessageAttachment{{ID: fileID, Name: "Sample.pdf",
		MIMEType: "application/pdf", Size: 18, Data: []byte("private-file-bytes"),
		ModelData: []byte("private-model-bytes")}})
	if len(metadata) != 1 || metadata[0].Data != nil || metadata[0].ModelData != nil {
		t.Fatal("history retained attachment bytes")
	}
	accepted := mobileTurn{ID: requestID, Attachments: metadata, Status: "completed"}
	record.Terminal = false
	record.Turns = []mobileTurn{accepted}
	if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
		t.Fatal(err)
	}
	send := func(prompt string, attachments []string, want int) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"request_id": requestID, "text": prompt, "attachments": attachments})
		reply := request(s, "POST", "/api/mobile/cli/sessions/"+id+"/messages", s.origin, string(body), true)
		if reply.Code != want {
			t.Fatalf("%d, %s", reply.Code, reply.Body.String())
		}
		if want == http.StatusOK {
			var v mobileSession
			if json.Unmarshal(reply.Body.Bytes(), &v) != nil || v.AcknowledgedRequestID != requestID || len(v.Turns) != 1 || !v.Turns[0].matchesMessage("", []string{fileID}) || strings.Contains(reply.Body.String(), "private-") {
				t.Fatal("missing receipt or attachment metadata")
			}
		}
	}
	send("", []string{fileID}, http.StatusOK)
	send("altered", []string{fileID}, http.StatusConflict)
	send("", []string{uuid.NewString()}, http.StatusConflict)
	merged := adoptedMobileTurns([]mobileTurn{accepted}, []mobileTurn{{ID: requestID, Status: "completed", Text: "PDF read"}})
	if len(merged) != 1 || merged[0].Text != "PDF read" || !merged[0].matchesMessage("", []string{fileID}) {
		t.Fatal("adopting the CLI history lost the attachment")
	}
}
