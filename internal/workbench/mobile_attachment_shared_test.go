package workbench

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// An opt-in verifier can hand synthetic files through the real upload handler,
// then read the committed references in the running guest without opening a user chat.
func TestMobileAttachmentSharedFixture(t *testing.T) {
	src, target := os.Getenv("CAGE_QA_ATTACHMENT_SOURCE"), os.Getenv("CAGE_QA_ATTACHMENT_TARGET")
	if src == "" || target == "" {
		t.Skip("requires a private source folder and a fresh shared QA directory")
	}
	st, e := os.Stat(src)
	if e != nil || st.Mode().Perm()&0077 != 0 {
		t.Fatal("expected private fixture source")
	}
	if !filepath.IsAbs(target) || !strings.HasPrefix(filepath.Base(target), "cage-attachment-qa-") {
		t.Fatal("refuse non-QA destination")
	}
	contents, e := os.ReadDir(target)
	if e != nil || len(contents) > 0 {
		t.Fatal("expected an empty directory")
	}
	s := testServer(t)
	view := mobileSession{mobileSummary: mobileSummary{ID: uuid.NewString(), Workspace: target}}
	receipts := map[string]string{}
	for _, name := range []string{"picture.png", "document.pdf", "document.docx", "workbook.xlsx"} {
		body, e := os.ReadFile(filepath.Join(src, name))
		if e != nil {
			t.Fatal(e)
		}
		id := uuid.NewString()
		for off := 0; off < len(body); off += phoneUploadChunk {
			result, e := s.doPhoneFile(context.Background(), view, phoneFileRequest{Action: "upload", Transfer: id, Name: name, Offset: int64(off), Size: int64(len(body)), Data: body[off:min(off+phoneUploadChunk, len(body))]})
			if e != nil {
				t.Fatal(e)
			}
			if off+phoneUploadChunk >= len(body) {
				done := result.(map[string]any)
				hash := sha256.Sum256(body)
				if done["sha256"] != hex.EncodeToString(hash[:]) {
					t.Fatal("digest mismatch")
				}
				ref := done["reference"].(string)
				file, e := os.ReadFile(ref)
				if e != nil || !bytes.Equal(file, body) {
					t.Fatal("upload lost bytes")
				}
				receipts[name] = ref
			}
		}
	}
	proof, _ := json.Marshal(receipts)
	if err := os.WriteFile(filepath.Join(src, "receipts.json"), proof, 0600); err != nil {
		t.Fatal(err)
	}
}
