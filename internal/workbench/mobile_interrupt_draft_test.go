package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func TestInterruptedDraftReceiptIsPerPhoneAndLastStoppedTurn(t *testing.T) {
	s, id, _ := metadataFixture(t)
	record, err := s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	turn := uuid.NewString()
	record.Turns = []mobileTurn{{ID: turn, Prompt: "  original\ninput ", Status: "stopped"}}
	if err = writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var slots []*phoneSlot
	for i := 1; i <= 2; i++ {
		slots = append(slots, &phoneSlot{roomCtx: ctx, roomProof: randomToken(), record: phoneRecord{ID: newPhoneID(), Seed: bytes.Repeat([]byte{byte(i)}, 32)}})
	}
	s.phones.slots = slots
	call := func(slot *phoneSlot, action, tid, generation string, code int) bool {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"action": action, "turn_id": tid, "generation": generation})
		w := phoneRequestForTest(t, s, "POST", "/api/mobile/cli/sessions/"+id+"/interrupt-draft", string(body), slot.roomProof)
		if w.Code != code {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body.String())
		}
		if code != 200 {
			return false
		}
		var result struct{ Available bool }
		if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Available
	}
	a, b := slots[0], slots[1]
	if !call(a, "check", turn, record.Generation, 200) || !call(a, "check", turn, record.Generation, 200) {
		t.Fatal("checking consumed draft")
	}
	call(a, "ack", turn, uuid.NewString(), 409)
	call(a, "ack", uuid.NewString(), record.Generation, 409)
	if call(a, "ack", turn, record.Generation, 200) || call(a, "ack", turn, record.Generation, 200) || call(a, "check", turn, record.Generation, 200) {
		t.Fatal("receipt did not survive a retry")
	}
	if !call(b, "check", turn, record.Generation, 200) {
		t.Fatal("one phone consumed the other phone's draft")
	}
	record, err = s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	record.Turns = append(record.Turns, mobileTurn{ID: uuid.NewString(), Status: "completed"})
	if err = writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
		t.Fatal(err)
	}
	call(b, "ack", turn, record.Generation, http.StatusConflict)
	call(b, "check", record.Turns[1].ID, record.Generation, http.StatusConflict)
	s.phones.slots = slots[:1]
	call(b, "check", turn, record.Generation, http.StatusForbidden)
}
