package workbench

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/sylvinus/agent-vm/internal/cliconversation"
	"github.com/sylvinus/agent-vm/internal/mobilelink"
	"github.com/sylvinus/agent-vm/internal/transfermeta"
)

func phoneMetadataPDF(signed bool) []byte {
	content := "BT /F1 12 Tf 20 30 Td (QA page content) Tj ET"
	xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:GPSLatitude="32,14N" exif:OffsetTimeOriginal="+08:00"/></rdf:RDF></x:xmpmeta>`
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /Metadata 7 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Title (QA report) /GPSLatitude (32,14N) /CreationDate (D:20261128010203+08'00') >>",
		fmt.Sprintf("<< /Type /Metadata /Subtype /XML /Length %d >>\nstream\n%s\nendstream", len(xmp), xmp),
	}
	if signed {
		objects = append(objects, "<< /Type /Sig /ByteRange [0 1 2 3] /Contents <00> >>")
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	start := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R /Info 6 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, start)
	return buf.Bytes()
}

func phoneMetadataOffice(t *testing.T, unsupported bool) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	members := map[string]string{"docProps/core.xml": `<coreProperties><Location>secret-gps</Location></coreProperties>`, "word/document.xml": `<document><body><p><r><t>QA article</t></r></p></body></document>`}
	if unsupported {
		members["word/media/picture.psd"] = "8BPSunsafe"
	}
	for name, data := range members {
		part, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func phoneMetadataPNG(t *testing.T) []byte {
	t.Helper()
	b := testPNGWithMetadata(t)
	var chunk bytes.Buffer
	payload := []byte("OffsetTimeOriginal=+08:00;GPSLongitude=121.13")
	binary.Write(&chunk, binary.BigEndian, uint32(len(payload)))
	chunk.WriteString("eXIf")
	chunk.Write(payload)
	binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(chunk.Bytes()[4:]))
	out := bytes.Clone(b[:len(b)-12])
	out = append(out, chunk.Bytes()...)
	return append(out, b[len(b)-12:]...)
}

func TestPhoneMessageMetadataIsCleanInCLIInput(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("CLI wire fixture requires Python 3")
	}
	s, session, project := metadataFixture(t)
	epoch, _ := s.account.access()
	slot := &phoneSlot{record: phoneRecord{ID: newPhoneID(), Seed: []byte(randomToken())}, roomCtx: epoch, roomProof: randomToken()}
	s.phones.slots = []*phoneSlot{slot}
	route := "/api/mobile/cli/sessions/" + session + "/attachments"
	r := httptest.NewRequest("POST", route, nil)
	r.Header.Set(mobilelink.PhoneRoomHeader, slot.roomProof)
	r = r.WithContext(context.WithValue(r.Context(), accountEpochKey{}, epoch))
	view := mobileSession{mobileSummary: mobileSummary{ID: session}}
	stage := func(name, mime string, data []byte) string {
		t.Helper()
		id := uuid.NewString()
		payload, _ := json.Marshal(phoneAttachmentChunk{ID: id, Name: name, MIME: mime, Size: int64(len(data)), Data: data})
		res := phoneRequestForTest(t, s, "POST", route, string(payload), slot.roomProof)
		var reply struct {
			Received int
			Policy   string `json:"metadata_policy"`
		}
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &reply) != nil || reply.Received != len(data) || reply.Policy != phoneMessageMetadataPolicy {
			t.Fatalf("stage %s: %d, %s", name, res.Code, res.Body.String())
		}
		return id
	}
	png, jpg, pdf, doc := phoneMetadataPNG(t), browserJPEGWithMetadata(t), phoneMetadataPDF(false), phoneMetadataOffice(t, false)
	const word = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	ids := []string{stage("image.png", "image/png", png), stage("photo.bin", "image/jpeg", jpg), stage("report.pdf", "application/pdf", pdf), stage("report.docx", word, doc)}
	// Capture the same stream-json frame the real Claude CLI reads from stdin.
	sink := filepath.Join(t.TempDir(), "message.json")
	runner := cliconversation.Runner{Command: func(ctx context.Context, _ string, _ []string) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, python, "-I", "-c", `import sys,json
msg=json.load(sys.stdin)
with open(sys.argv[1],"w") as f: json.dump(msg,f)
sid=msg["session_id"]
print(json.dumps({"type":"system","subtype":"init","session_id":sid}))
print(json.dumps({"type":"result","subtype":"success","session_id":sid,"result":"ok"}))`, sink), nil
	}}
	for _, allow := range []bool{false, true} {
		s.preferences.TransferAllowUnclean = allow
		prepared, err := s.loadPhoneMessageAttachments(r, view, ids)
		if err != nil {
			t.Fatal(err)
		}
		var media []cliconversation.Attachment
		for _, a := range prepared {
			media = append(media, a.nativeContent())
		}
		_, err = runner.Run(context.Background(), cliconversation.Turn{Workspace: project, SessionID: session, Attachments: media}, nil)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(sink)
		if err != nil {
			t.Fatal(err)
		}
		var frame struct {
			Message struct {
				Content []struct {
					Source struct {
						Type string
						MIME string `json:"media_type"`
						Data string
					}
				}
			}
		}
		if err = json.Unmarshal(raw, &frame); err != nil || len(frame.Message.Content) != len(media) {
			t.Fatalf("invalid model frame: %v", err)
		}
		for i, original := range [][]byte{png, jpg} {
			source := frame.Message.Content[i].Source
			b, err := base64.StdEncoding.DecodeString(source.Data)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(b, []byte("GPS")) || bytes.Contains(b, []byte("+08:00")) || !bytes.Contains(original, []byte("GPS")) {
				t.Fatal("image metadata survived sending")
			}
			before, _, e1 := image.Decode(bytes.NewReader(original))
			after, _, e2 := image.Decode(bytes.NewReader(b))
			if e1 != nil || e2 != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("image pixels changed")
			}
		}
		pdfBody, err := base64.StdEncoding.DecodeString(frame.Message.Content[2].Source.Data)
		if err != nil {
			t.Fatal(err)
		}
		ctx, err := api.ReadContext(context.Background(), bytes.NewReader(pdfBody), model.NewStatelessConfiguration())
		if err != nil {
			t.Fatal(err)
		}
		if err := api.ValidateContext(context.Background(), ctx); err != nil {
			t.Fatal(err)
		}
		root, err := ctx.Catalog()
		if err != nil {
			t.Fatal(err)
		}
		sd, _, err := ctx.DereferenceStreamDict(root["Metadata"])
		if err != nil {
			t.Fatal(err)
		}
		if err = ctx.DecodeStream(sd); err != nil {
			t.Fatal(err)
		}
		info, err := ctx.DereferenceDict(*ctx.Info)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(sd.Content, []byte("32,14N")) || bytes.Contains(sd.Content, []byte("+08:00")) || info["GPSLatitude"] != nil || info["CreationDate"] != nil {
			t.Fatal("PDF Info or XMP retained regional data")
		}
		page, _, _, err := ctx.PageDict(context.Background(), 1, false)
		if err != nil {
			t.Fatal(err)
		}
		body, err := ctx.PageContent(page, 1)
		if err != nil || !bytes.Contains(body, []byte("QA page content")) {
			t.Fatal("PDF page lost content")
		}
		text := frame.Message.Content[3].Source
		if text.Type != "text" || text.MIME != "text/plain" || !strings.Contains(text.Data, "QA article") || strings.Contains(text.Data, "secret-gps") {
			t.Fatal("Office text conversion did not preserve document body")
		}
		originals := [][]byte{png, jpg, pdf, doc}
		for i, id := range ids {
			if !bytes.Equal(s.phoneAttachmentCache.files[phoneAttachmentKey{slot.peer(), session, id}].Data, originals[i]) {
				t.Fatal("original attachment mutated")
			}
		}
	}
	signed := phoneMetadataPDF(true)
	signedID := stage("signed.pdf", "application/pdf", signed)
	nestedID := stage("nested.docx", word, phoneMetadataOffice(t, true))
	for _, id := range []string{signedID, nestedID} {
		s.preferences.TransferAllowUnclean = false
		if _, err := s.loadPhoneMessageAttachments(r, view, []string{id}); !errors.Is(err, transfermeta.ErrMalformed) {
			t.Fatal("unsafe rewrite accepted", err)
		}
		s.preferences.TransferAllowUnclean = true
		files, err := s.loadPhoneMessageAttachments(r, view, []string{id})
		if err != nil {
			t.Fatal(err)
		}
		if id == signedID && !bytes.Equal(files[0].nativeContent().Data, signed) {
			t.Fatal("signed PDF must stay intact on explicit original transfer")
		}
	}
	s.preferences.TransferAllowUnclean = false
	// A denied transfer must not admit a turn, discard the user's draft, or
	// expose parser internals to the phone.
	record, err := s.mobileCLI.record(s.profile, session)
	if err != nil {
		t.Fatal(err)
	}
	record.Terminal = false
	if err := writePrivate(mobileRecordPath(s.profile, session), record); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"request_id": uuid.NewString(), "attachments": []string{signedID}})
	rejected := phoneRequestForTest(t, s, "POST", "/api/mobile/cli/sessions/"+session+"/messages", string(body), slot.roomProof)
	policyError := strings.TrimSpace(rejected.Body.String())
	if rejected.Code != http.StatusUnprocessableEntity || (policyError != transfermeta.ErrMalformed.Error() && policyError != transfermeta.ErrUnsupported.Error()) {
		t.Fatalf("wrong send-time rejection: %d %s", rejected.Code, rejected.Body.String())
	}
	record, err = s.mobileCLI.record(s.profile, session)
	if err != nil || len(record.Turns) != 0 {
		t.Fatal("rejected attachment entered history")
	}
	renamed := stage("renamed.txt", "text/plain", signed)
	if _, err := s.loadPhoneMessageAttachments(r, view, []string{renamed}); !errors.Is(err, transfermeta.ErrMalformed) {
		t.Fatal("renamed signed PDF bypassed cleaning", err)
	}
}
