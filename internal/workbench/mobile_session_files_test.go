package workbench

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testPhoneFiles(t *testing.T) (*Server, mobileSession, phoneFileRoot, phoneFileRoot) {
	t.Helper()
	s := testServer(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	project := filepath.Join(home, "project")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	roots, err := phoneRoots(project)
	if err != nil {
		t.Fatal(err)
	}
	return s, mobileSession{mobileSummary: mobileSummary{ID: uuid.NewString(), Workspace: project}}, roots[0], roots[1]
}
func TestPhoneAttachmentsRetriesAndScopedFileOps(t *testing.T) {
	s, view, a, b := testPhoneFiles(t)
	call := func(req phoneFileRequest) any {
		t.Helper()
		v, e := s.doPhoneFile(context.Background(), view, req)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	req := phoneFileRequest{Action: "upload", Transfer: uuid.NewString(), Name: "手机截图 1.png", Size: 63000, Data: bytes.Repeat([]byte("a"), phoneUploadChunk)}
	first := call(req).(map[string]any)
	if first["received"] != int64(phoneUploadChunk) {
		t.Fatal(first)
	}
	_ = call(req)
	bad := req
	bad.Data = []byte("wrong")
	if _, e := s.doPhoneFile(context.Background(), view, bad); e == nil {
		t.Fatal("different replay accepted")
	}
	content := append(append([]byte{}, req.Data...), bytes.Repeat([]byte("b"), int(req.Size)-phoneUploadChunk)...)
	req.Offset = phoneUploadChunk
	req.Data = content[req.Offset:]
	completed := call(req).(map[string]any)
	if completed["sha256"] != fmt.Sprintf("%x", sha256.Sum256(content)) {
		t.Fatal(completed)
	}
	_ = call(req)
	name := completed["path"].(string)
	original := filepath.Join(a.Path, name)
	got, e := os.ReadFile(original)
	if e != nil || !bytes.Equal(content, got) {
		t.Fatal("transcript attachment unreadable")
	}
	stat := call(phoneFileRequest{Action: "stat", Reference: completed["reference"].(string)}).(map[string]any)
	version := stat["version"].(string)
	if stat["size"] != int64(len(content)) {
		t.Fatal(stat)
	}
	_ = call(phoneFileRequest{Action: "copy", Root: a.ID, Path: name, Version: version, ToRoot: b.ID, ToDir: "."})
	dest := filepath.Join(b.Path, req.Name)
	got, e = os.ReadFile(dest)
	if e != nil || !bytes.Equal(content, got) {
		t.Fatal("copy corrupted")
	}
	_ = call(phoneFileRequest{Action: "delete", Root: a.ID, Path: name, Version: version})
	if _, e = os.Stat(original); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	stat = call(phoneFileRequest{Action: "stat", Root: b.ID, Path: req.Name}).(map[string]any)
	_ = call(phoneFileRequest{Action: "move", Root: b.ID, Path: req.Name, Version: stat["version"].(string), ToRoot: a.ID, ToDir: "."})
	if _, e = os.Stat(dest); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	old := call(phoneFileRequest{Action: "stat", Root: a.ID, Path: req.Name}).(map[string]any)
	if e = os.WriteFile(filepath.Join(a.Path, req.Name), []byte("new from computer"), 0600); e != nil {
		t.Fatal(e)
	}
	edit := phoneFileRequest{Action: "save", Root: a.ID, Path: req.Name, Version: old["version"].(string), Transfer: uuid.NewString(), Size: 5, Data: []byte("phone")}
	if _, e = s.doPhoneFile(context.Background(), view, edit); e == nil {
		t.Fatal("stale edit overwritten")
	}
	got, _ = os.ReadFile(filepath.Join(a.Path, req.Name))
	if string(got) != "new from computer" {
		t.Fatal("lost edit")
	}
}
func TestPhoneFileLocationAndLegacyGrants(t *testing.T) {
	s, v, a, b := testPhoneFiles(t)
	requested := []phoneFileRequest{{Action: "stat", Root: a.ID, Path: "../outside"}, {Action: "stat", Root: a.ID, Path: ".git/config"}, {Action: "stat", Root: "missing", Path: "file"}, {Action: "upload", Transfer: uuid.NewString(), Name: "../oops"}}
	for _, req := range requested {
		if _, err := s.doPhoneFile(context.Background(), v, req); err == nil {
			t.Fatal(req.Action)
		}
	}
	outside := filepath.Join(b.Path, "other")
	os.WriteFile(outside, []byte("private"), 0600)
	os.Symlink(outside, filepath.Join(a.Path, "alias"))
	if _, err := s.doPhoneFile(context.Background(), v, phoneFileRequest{Action: "stat", Root: a.ID, Path: "alias"}); err == nil {
		t.Fatal("symlink read")
	}
	v.Turns = []mobileTurn{{Prompt: "other"}}
	if _, err := s.doPhoneFile(context.Background(), v, phoneFileRequest{Action: "stat", Reference: "other"}); err == nil {
		t.Fatal("prompt granted read")
	}
	os.WriteFile(filepath.Join(a.Path, "file"), []byte("hello"), 0600)
	q := phoneFileRequest{Action: "stat", Root: a.ID, Path: "file"}
	if _, err := s.doPhoneFile(context.Background(), v, q); err != nil {
		t.Fatal(err)
	}
	writePrivate(filepath.Join(s.profile, "mobile-folder-grants.json"), []any{})
	if _, err := s.doPhoneFile(context.Background(), v, q); err != nil {
		t.Fatal(err)
	}
}
func TestPairedPhoneBrowsesAndEditsHostWithoutDirectorySetup(t *testing.T) {
	s, _, _, home := testPhoneFiles(t)
	s.ready = true
	epoch, cancel := context.WithCancel(context.Background())
	defer cancel()
	slot := &phoneSlot{record: phoneRecord{ID: newPhoneID(), Seed: []byte(randomToken())}, roomCtx: epoch, roomProof: randomToken()}
	s.phones.slots = []*phoneSlot{slot}
	post := func(endpoint string, in any, status int) map[string]json.RawMessage {
		t.Helper()
		body, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		w := phoneRequestForTest(t, s, "POST", "/api/mobile/cli/"+endpoint, string(body), slot.roomProof)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", endpoint, body, w.Code, w.Body.String())
		}
		var out map[string]json.RawMessage
		if status == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
				t.Fatal(e)
			}
		}
		return out
	}
	for _, route := range []string{"project-folders", "file-browser"} {
		var roots []phoneFileRoot
		if err := json.Unmarshal(post(route, map[string]string{"action": "roots"}, 200)["roots"], &roots); err != nil {
			t.Fatal(err)
		}
		if len(roots) != 2 || roots[0].ID != "home" || roots[1].ID != "computer" {
			t.Fatalf("desktop locations missing: %#v", roots)
		}
	}
	// Use an ordinary host directory outside the temporary HOME and without
	// granting or sharing any project. Verify hidden files are normal entries.
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item := filepath.Join(outside, ".settings.cfg")
	if err := os.WriteFile(item, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	disk := filepath.VolumeName(outside) + string(filepath.Separator)
	sub, err := filepath.Rel(disk, outside)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.ToSlash(filepath.Join(sub, filepath.Base(item)))
	var entries []phoneFileEntry
	if err := json.Unmarshal(post("file-browser", phoneFileRequest{Action: "list", Root: "computer", Path: filepath.ToSlash(sub)}, 200)["entries"], &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != filepath.Base(item) {
		t.Fatalf("host file missing: %#v", entries)
	}
	post("file-browser", phoneFileRequest{Action: "save", Root: "computer", Path: file, Version: entries[0].Version, Transfer: uuid.NewString(), Size: 5, Data: []byte("after")}, 200)
	if b, e := os.ReadFile(item); e != nil || string(b) != "after" {
		t.Fatalf("host file not edited: %v", e)
	}
	// Browsing the computer grants no guest mount. The ordinary desktop
	// sharing validation still rejects the entire home directory.
	w := phoneRequestForTest(t, s, "POST", "/api/mobile/cli/project-folders", `{"action":"share","root":"home","directory":"."}`, slot.roomProof)
	if w.Code == 200 || !strings.Contains(w.Body.String(), "具体项目") {
		t.Fatalf("home share: %d %s", w.Code, w.Body.String())
	}
	if _, err := s.projectWorkspace(home.Path); err == nil {
		t.Fatal("home was shared")
	}
	cancel()
	post("file-browser", map[string]string{"action": "roots"}, 403)
}

func TestPhoneOfficeWorkbookPreview(t *testing.T) {
	f, e := os.Create(filepath.Join(t.TempDir(), "result.xlsx"))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, xml := range map[string]string{
		"xl/workbook.xml":            `<workbook><sheets><sheet name="成绩" id="r1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="r1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<sst><si><t>张三</t></si></sst>`,
		"xl/worksheets/sheet1.xml":   `<worksheet><sheetData><row><c r="A1" t="s"><v>0</v></c><c r="C1"><v>95</v></c></row></sheetData></worksheet>`} {
		w, e := zw.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		w.Write([]byte(xml))
	}
	if e = zw.Close(); e != nil {
		t.Fatal(e)
	}
	st, _ := f.Stat()
	d, e := previewPhoneOffice(f, st, 0)
	if e != nil {
		t.Fatal(e)
	}
	row := d.(map[string]any)["rows"].([][]string)[0]
	if len(row) != 3 || row[0] != "张三" || row[2] != "95" {
		t.Fatalf("incorrect worksheet: %#v", row)
	}
}
