package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/sylvinus/agent-vm/internal/transfermeta"
)

func TestPhoneMessageFileRetryAndUnlockLifetime(t *testing.T) {
	cache := new(phoneAttachmentCache)
	epoch, lock := context.WithCancel(context.Background())
	defer lock()
	id := uuid.NewString()
	key := phoneAttachmentKey{"phone", "session", id}
	body := locationPNG(t)
	c := phoneAttachmentChunk{ID: id, Name: "test.png", MIME: "image/png", Size: int64(len(body)), Data: body[:8]}
	for i := 0; i < 2; i++ {
		n, err := cache.append(epoch, key, c)
		if err != nil || n != 8 {
			t.Fatal(n, err)
		}
	}
	c.Data = []byte("mismatch")
	if _, err := cache.append(epoch, key, c); err == nil {
		t.Fatal("conflicting retransmission accepted")
	}
	c.Offset = 8
	c.Data = body[8:]
	if _, err := cache.append(epoch, key, c); err != nil {
		t.Fatal(err)
	}
	capture := cache.files[key].phoneMessageAttachment
	if !bytes.Equal(capture.Data, body) || capture.prepareModelData(transfermeta.Options{}) != nil {
		t.Fatal("wrong native attachment")
	}
	raw, _ := json.Marshal(capture)
	if bytes.Contains(raw, []byte("GPSLatitude")) || bytes.Contains(raw, []byte("iVBOR")) {
		t.Fatal("binary content persisted in host metadata")
	}
	lock()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		cache.mu.Lock()
		empty := len(cache.files) == 0 && cache.used == 0
		cache.mu.Unlock()
		if empty {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("bytes survived the account lock")
}

func TestPhoneTextAttachmentFormats(t *testing.T) {
	// Text can intentionally describe a geographic region; only capture metadata is cleaned.
	body := []byte("latitude = 32.14\r\noffset = +08:00\nvalue = 中文🥭\n")
	cases := []struct{ name, mime string }{
		{"settings.cfg", "application/octet-stream"},
		{"settings.yml", "application/x-yaml"},
		{"config.toml", "application/toml"},
		{"script.js", "application/javascript; charset=utf-8"},
		{"index.ts", "video/mp2t"},
		{"main.py", "text/x-python"},
		{"note.unknown", "application/vnd.example.notes"},
		{"LICENSE", ""},
		{"Makefile", "application/octet-stream"},
		{".gitignore", "application/octet-stream"},
		{".env", "text/plain"},
		{".editorconfig", ""},
		{"test.xml", "application/xml"},
		{"file.csv", "text/csv"},
		{"file.json", "application/json"},
		{"file.md", "text/markdown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			epoch, cancel := context.WithCancel(context.Background())
			defer cancel()
			id := uuid.NewString()
			cache := new(phoneAttachmentCache)
			key := phoneAttachmentKey{"phone", "session", id}
			if _, err := cache.append(epoch, key, phoneAttachmentChunk{ID: id, Name: tc.name, MIME: tc.mime, Size: int64(len(body)), Data: body}); err != nil {
				t.Fatal(err)
			}
			a := cache.files[key].phoneMessageAttachment
			for _, allow := range []bool{true, false} {
				copy := a
				if err := copy.prepareModelData(transfermeta.Options{AllowUnclean: allow}); err != nil {
					t.Fatal(err)
				}
				if copy.ModelMIME != "text/plain" || !bytes.Equal(copy.ModelData, body) {
					t.Fatal("plain content modified")
				}
			}
		})
	}
}

func TestPhoneTextAttachmentEncodingAndBinaryRejection(t *testing.T) {
	want := []byte("A🥭\r\n")
	for _, wire := range [][]byte{
		{0xff, 0xfe, 0x41, 0, 0x3e, 0xd8, 0x6d, 0xdd, 13, 0, 10, 0},
		{0xfe, 0xff, 0, 0x41, 0xd8, 0x3e, 0xdd, 0x6d, 0, 13, 0, 10},
	} {
		a := phoneMessageAttachment{Name: "data.txt", MIMEType: "text/plain", Data: wire}
		if err := a.prepareModelData(transfermeta.Options{}); err != nil || !bytes.Equal(a.ModelData, want) {
			t.Fatalf("transcode: %v %q", err, a.ModelData)
		}
	}
	for name, wire := range map[string][]byte{
		"NUL after a long text prefix":   append(bytes.Repeat([]byte("a"), 700), 0),
		"invalid UTF8":                   []byte{0x61, 0xff},
		"broken UTF16 surrogate":         []byte{0xfe, 0xff, 0xd8, 0x00, 0x00, 0x41},
		"truncated UTF16":                []byte{0xff, 0xfe, 0x41},
		"zip":                            []byte("PK\x03\x04payload"),
		"renamed photograph":             phoneMetadataPNG(t),
		"signed PDF disguised as source": phoneMetadataPDF(true),
	} {
		for _, allow := range []bool{true, false} {
			a := phoneMessageAttachment{Name: "data.ts", MIMEType: phoneAttachmentMIME("data.ts", "text/plain"), Data: wire}
			if err := a.prepareModelData(transfermeta.Options{AllowUnclean: allow}); err == nil {
				t.Fatal(name, "accepted")
			}
		}
	}
}
