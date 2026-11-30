package workbench

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sylvinus/agent-vm/internal/paths"
)

// Keep each binary chunk within the existing authenticated transport envelope.
const phoneUploadChunk = 48 << 10
const phoneDownloadChunk = 512 << 10
const phoneAttachmentFolder = "Cage Attachments"

var phoneFileMutations sync.Mutex

type phoneFileRequest struct {
	Variant   string `json:"variant,omitempty"`
	Action    string `json:"action"`
	Root      string `json:"root,omitempty"`
	Path      string `json:"path,omitempty"`
	Reference string `json:"reference,omitempty"`
	ToRoot    string `json:"to_root,omitempty"`
	ToDir     string `json:"to_dir,omitempty"`
	Version   string `json:"version,omitempty"`
	Transfer  string `json:"transfer,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Offset    int64  `json:"offset,omitempty"`
	Part      int    `json:"part,omitempty"`
	Data      []byte `json:"data,omitempty"`
	Name      string `json:"name,omitempty"`
}
type phoneFileRoot struct {
	ID       string               `json:"id"`
	Name     string               `json:"name"`
	Path     string               `json:"-"`
	Writable bool                 `json:"writable"`
	Parent   *phoneFolderLocation `json:"parent,omitempty"`
}
type phoneFolderLocation struct {
	Root string `json:"root"`
	Path string `json:"path"`
}
type phoneFileEntry struct {
	Name    string `json:"name"`
	Dir     bool   `json:"dir"`
	Size    int64  `json:"size"`
	Version string `json:"version"`
}
type fileProblem struct {
	code    int
	message string
}

func (p *fileProblem) Error() string { return p.message }
func fileConflict() error {
	return &fileProblem{409, "文件已改变，请重新读取后再操作。"}
}
func phoneHostName(s string) bool {
	return s != "" && s != "." && s != ".." && filepath.IsLocal(s) && filepath.Base(s) == s && !strings.ContainsAny(s, "/\\:") && len(s) <= 255 && strings.IndexFunc(s, unicode.IsControl) < 0
}
func normalPhoneName(s string) bool {
	return phoneHostName(s) && !strings.HasPrefix(s, ".")
}
func phoneRel(s string) (string, error) {
	if s == "" || s == "." {
		return ".", nil
	}
	if !fs.ValidPath(s) || len(s) > 4096 {
		return "", fs.ErrPermission
	}
	for _, part := range strings.Split(s, "/") {
		if !phoneHostName(part) {
			return "", fs.ErrPermission
		}
	}
	return filepath.FromSlash(s), nil
}
func openPhoneRoot(folder phoneFileRoot) (*os.Root, error) {
	real, e := paths.Real(folder.Path)
	if e != nil || !paths.Equal(real, paths.Host(folder.Path)) {
		return nil, fs.ErrPermission
	}
	return os.OpenRoot(real)
}
func checkPhoneFilePath(r *os.Root, p string) error {
	if p == "." {
		return nil
	}
	at := ""
	for _, elem := range strings.Split(p, string(filepath.Separator)) {
		at = filepath.Join(at, elem)
		info, e := r.Lstat(at)
		if e != nil {
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fs.ErrPermission
		}
	}
	return nil
}
func phoneFileVersion(i fs.FileInfo) string {
	return fmt.Sprintf("%x-%x", i.Size(), i.ModTime().UnixNano())
}
func phoneRegularFile(r *os.Root, p, version string) (*os.File, fs.FileInfo, error) {
	if err := checkPhoneFilePath(r, p); err != nil {
		return nil, nil, err
	}
	info, err := r.Lstat(p)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fs.ErrPermission
	}
	f, err := r.Open(p)
	if err != nil {
		return nil, nil, err
	}
	actual, err := f.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) || (version != "" && phoneFileVersion(actual) != version) {
		f.Close()
		return nil, nil, fileConflict()
	}
	return f, actual, nil
}

// These are navigation shortcuts. The host process's filesystem permissions
// apply at each operation. Only the separate connectProject action mounts a
// selected directory in the guest.
func phoneRoots(workspace string) ([]phoneFileRoot, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return nil, err
	}
	computer := filepath.VolumeName(home) + string(filepath.Separator)
	roots := []phoneFileRoot{}
	volumeRoot := func(id, name, dir string) phoneFileRoot {
		return phoneFileRoot{ID: id, Name: name, Path: dir, Writable: true}
	}
	if workspace != "" {
		// A detached project must not make the personal directory unbrowsable.
		if project, e := filepath.EvalSymlinks(workspace); e == nil && paths.Equal(project, filepath.Clean(workspace)) {
			roots = append(roots, volumeRoot("project", filepath.Base(project), project))
		}
	}
	roots = append(roots, volumeRoot("home", "个人目录", home), volumeRoot("computer", "电脑", computer))
	if len(roots) > 2 {
		drive := filepath.VolumeName(roots[0].Path) + string(filepath.Separator)
		if !paths.Equal(drive, computer) {
			roots = append(roots, volumeRoot("project-volume", drive, drive))
		}
	}
	for i := range roots {
		dir := roots[i].Path
		parent := filepath.Dir(dir)
		if parent == dir {
			continue
		}
		driveID := "computer"
		if !paths.Equal(filepath.VolumeName(dir), filepath.VolumeName(home)) {
			driveID = "project-volume"
		}
		base := filepath.VolumeName(dir) + string(filepath.Separator)
		rel, err := filepath.Rel(base, parent)
		if err != nil {
			return nil, err
		}
		roots[i].Parent = &phoneFolderLocation{Root: driveID, Path: filepath.ToSlash(rel)}
	}
	return roots, nil
}
func findPhoneRoot(list []phoneFileRoot, id string) (phoneFileRoot, error) {
	for _, v := range list {
		if v.ID == id {
			return v, nil
		}
	}
	return phoneFileRoot{}, fs.ErrPermission
}
func (s *Server) phoneWorkspaceFiles(w http.ResponseWriter, r *http.Request) {
	if !s.devPhoneAccess(r) {
		http.Error(w, "需要已解锁且配对的手机连接。", 403)
		return
	}
	var in phoneFileRequest
	if !readJSON(w, r, &in, 72<<10) {
		return
	}
	if in.Reference != "" || in.Action == "upload" {
		http.Error(w, "请从会话添加附件。", 403)
		return
	}
	// Bind resumable edits outside of a conversation to the paired phone.
	s.phones.mu.Lock()
	slot := s.phones.matchPhoneLocked(r)
	peer := ""
	if slot != nil {
		peer = slot.peer()
	}
	s.phones.mu.Unlock()
	if len(peer) < 32 {
		http.Error(w, "需要当前设备连接。", 403)
		return
	}
	owner := peer[:8] + "-" + peer[8:12] + "-4" + peer[13:16] + "-a" + peer[17:20] + "-" + peer[20:32]
	s.respondPhoneFile(w, r, mobileSession{mobileSummary: mobileSummary{ID: owner}}, in)
}

func (s *Server) mobileSessionFiles(w http.ResponseWriter, r *http.Request) {
	if !s.devPhoneAccess(r) {
		http.Error(w, "需要已解锁且配对的手机连接。", 403)
		return
	}
	var in phoneFileRequest
	if !readJSON(w, r, &in, 72<<10) {
		return
	}
	view, _, ok := s.authorizedMobileSessionRecord(w, r)
	if !ok {
		return
	}
	if view.Archived || isClientMountPath(view.Workspace) {
		http.Error(w, "当前项目不能传输文件。", 409)
		return
	}
	s.respondPhoneFile(w, r, view, in)
}

func (s *Server) respondPhoneFile(w http.ResponseWriter, r *http.Request, view mobileSession, in phoneFileRequest) {
	out, err := s.doPhoneFile(r.Context(), view, in)
	if err != nil {
		var p *fileProblem
		switch {
		case errors.As(err, &p):
			http.Error(w, p.message, p.code)
		case errors.Is(err, fs.ErrPermission):
			http.Error(w, "电脑上的当前账户无法访问该文件或目录。", 403)
		case errors.Is(err, fs.ErrNotExist):
			http.Error(w, "文件已移走或不可读取。", 404)
		case errors.Is(err, fs.ErrExist):
			http.Error(w, "目标中已有同名文件。", 409)
		case errors.Is(err, fs.ErrInvalid):
			http.Error(w, "文件操作参数无效。", 400)
		default:
			http.Error(w, "无法完成文件操作，请检查电脑空间、权限并重试。", 500)
		}
		return
	}
	jsonReply(w, out)
}
func (s *Server) doPhoneFile(ctx context.Context, view mobileSession, in phoneFileRequest) (any, error) {
	list, err := phoneRoots(view.Workspace)
	if err != nil {
		return nil, err
	}
	if in.Action == "roots" {
		return map[string]any{"roots": list}, nil
	}
	if in.Action == "upload" || in.Action == "save" || in.Action == "cancel" {
		return s.phoneUpload(ctx, view, list, in)
	}
	folder, err := findPhoneRoot(list, in.Root)
	rel := in.Path
	if in.Reference != "" {
		if in.Root != "" || in.Path != "" || (in.Action != "read" && in.Action != "stat" && in.Action != "office" && in.Action != "video") {
			return nil, fs.ErrPermission
		}
		found := slices.ContainsFunc(view.Turns, func(t mobileTurn) bool {
			return phoneTranscriptReferences(t.Text, in.Reference)
		})
		name, e := mediaFileName(guestPath(view.Workspace), view.mediaWorkingDir, in.Reference)
		if e != nil {
			return nil, e
		}
		if !found {
			// A user's message must not itself grant file-read permission.
			// References to that session's committed uploads are separately bound.
			parts := strings.Split(filepath.ToSlash(name), "/")
			if len(parts) != 3 || parts[0] != phoneAttachmentFolder || !mobileID(parts[1]) || !normalPhoneName(parts[2]) {
				return nil, fs.ErrPermission
			}
			receipt, e := os.ReadFile(filepath.Join(s.profile, "phone-transfers", view.ID, parts[1], "complete.json"))
			if e != nil {
				return nil, fs.ErrPermission
			}
			var done struct{ Path string }
			if json.Unmarshal(receipt, &done) != nil || done.Path != filepath.ToSlash(name) {
				return nil, fs.ErrPermission
			}
		}
		folder = phoneFileRoot{Path: view.Workspace}
		rel = filepath.ToSlash(name)
		err = nil
	}
	if err != nil {
		return nil, err
	}
	p, err := phoneRel(rel)
	if err != nil {
		return nil, err
	}
	root, err := openPhoneRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if in.Action == "list" {
		return listPhoneDir(root, p)
	}
	f, info, err := phoneRegularFile(root, p, in.Version)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	item := phoneFileEntry{Name: info.Name(), Size: info.Size(), Version: phoneFileVersion(info)}
	if in.Variant != "" || in.Action == "video" {
		if in.Variant != "mp4" {
			return nil, fs.ErrInvalid
		}
		return s.compatiblePhoneVideo(ctx, root, p, filepath.Join(folder.Path, p), in, info)
	}
	switch in.Action {
	case "stat":
		var edit map[string]string
		full := filepath.Join(folder.Path, p)
		for _, g := range list {
			if !g.Writable {
				continue
			}
			rel, e := filepath.Rel(g.Path, full)
			if e != nil || rel == "." || !filepath.IsLocal(rel) {
				continue
			}
			if _, e = phoneRel(filepath.ToSlash(rel)); e != nil {
				continue
			}
			edit = map[string]string{"root": g.ID, "path": filepath.ToSlash(rel)}
			break
		}
		return map[string]any{"name": item.Name, "size": item.Size, "version": item.Version, "edit": edit}, nil
	case "office":
		return previewPhoneOffice(f, info, in.Part)
	case "read":
		if in.Offset < 0 || in.Offset > info.Size() || in.Version == "" {
			return nil, fs.ErrInvalid
		}
		data := make([]byte, min(info.Size()-in.Offset, phoneDownloadChunk))
		if _, err := f.ReadAt(data, in.Offset); err != nil && !(len(data) == 0 && err == io.EOF) {
			return nil, fileConflict()
		}
		after, e := f.Stat()
		if e != nil || phoneFileVersion(after) != item.Version {
			return nil, fileConflict()
		}
		return map[string]any{"data": data, "size": info.Size(), "version": item.Version}, nil
	case "delete", "copy", "move":
		phoneFileMutations.Lock()
		defer phoneFileMutations.Unlock()
		if in.Version == "" {
			return nil, fs.ErrInvalid
		}
		if in.Action != "copy" && !folder.Writable {
			return nil, fs.ErrPermission
		}
		if in.Action != "delete" {
			to, e := findPhoneRoot(list, in.ToRoot)
			if e != nil || !to.Writable {
				return nil, fs.ErrPermission
			}
			targetRoot, e := openPhoneRoot(to)
			if e != nil {
				return nil, e
			}
			defer targetRoot.Close()
			dir, e := phoneRel(in.ToDir)
			if e != nil {
				return nil, e
			}
			if e = checkPhoneFilePath(targetRoot, dir); e != nil {
				return nil, e
			}
			t := filepath.Join(dir, filepath.Base(p))
			if paths.Equal(folder.Path, to.Path) && p == t {
				return nil, fs.ErrExist
			}
			if err = publishPhoneFile(ctx, targetRoot, t, f, info.Mode().Perm(), ""); err != nil {
				return nil, err
			}
		}
		if in.Action != "copy" {
			actual, e := root.Lstat(p)
			if e != nil || !os.SameFile(info, actual) || phoneFileVersion(actual) != in.Version {
				return nil, fileConflict()
			}
			if e = root.Remove(p); e != nil {
				return nil, e
			}
		}
		return map[string]bool{"ok": true}, nil
	}
	return nil, fs.ErrInvalid
}
func listPhoneDir(root *os.Root, p string) (any, error) {
	if err := checkPhoneFilePath(root, p); err != nil {
		return nil, err
	}
	f, e := root.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	entries, e := f.ReadDir(-1)
	if e != nil {
		return nil, e
	}
	result := make([]phoneFileEntry, 0, len(entries))
	for _, v := range entries {
		if !phoneHostName(v.Name()) || v.Type()&os.ModeSymlink != 0 {
			continue
		}
		i, e := v.Info()
		if e != nil || !(i.IsDir() || i.Mode().IsRegular()) {
			continue
		}
		result = append(result, phoneFileEntry{Name: v.Name(), Dir: i.IsDir(), Size: i.Size(), Version: phoneFileVersion(i)})
	}
	slices.SortFunc(result, func(a, b phoneFileEntry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return map[string]any{"entries": result}, nil
}
func publishPhoneFile(ctx context.Context, root *os.Root, target string, src *os.File, mode os.FileMode, expected string) error {
	tmp := filepath.Join(filepath.Dir(target), ".cage-transfer-"+randomToken())
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	before, err := src.Stat()
	if err != nil {
		f.Close()
		return err
	}
	buf := make([]byte, 128<<10)
	for err == nil {
		if err = ctx.Err(); err != nil {
			break
		}
		n, e := src.Read(buf)
		if n > 0 {
			_, err = f.Write(buf[:n])
		}
		if e != nil {
			if e != io.EOF {
				err = e
			}
			break
		}
	}
	if err == nil {
		after, e := src.Stat()
		if e != nil || phoneFileVersion(after) != phoneFileVersion(before) {
			err = fileConflict()
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if expected == "" {
		return root.Link(tmp, target)
	}
	info, e := root.Lstat(target)
	if e != nil || !info.Mode().IsRegular() || phoneFileVersion(info) != expected {
		return fileConflict()
	}
	return root.Rename(tmp, target)
}

type phoneTransferMeta struct {
	Session, Action, Root, Path, Name, Version string
	Size                                       int64
}

func (s *Server) phoneUpload(ctx context.Context, view mobileSession, roots []phoneFileRoot, in phoneFileRequest) (any, error) {
	if !mobileID(in.Transfer) || !mobileID(view.ID) {
		return nil, fs.ErrInvalid
	}
	phoneFileMutations.Lock()
	defer phoneFileMutations.Unlock()
	parent := filepath.Join(s.profile, "phone-transfers", view.ID)
	dir := filepath.Join(parent, in.Transfer)
	stage := filepath.Join(dir, "payload")
	metaPath := filepath.Join(dir, "metadata.json")
	if in.Action == "cancel" {
		return map[string]bool{"ok": true}, os.RemoveAll(dir)
	}
	if in.Size > 2<<30 {
		return nil, &fileProblem{413, "单个文件超过电脑端 2 GiB 的传输上限。"}
	}
	if in.Size < 0 || in.Offset < 0 || in.Offset > in.Size || int64(len(in.Data)) > in.Size-in.Offset || len(in.Data) > phoneUploadChunk {
		return nil, fs.ErrInvalid
	}
	if len(in.Data) == 0 && in.Offset != in.Size {
		return nil, fs.ErrInvalid
	}
	var folder phoneFileRoot
	var target string
	var err error
	switch in.Action {
	case "upload":
		if !normalPhoneName(in.Name) || in.Path != "" || in.Root != "" || in.Version != "" {
			return nil, fs.ErrInvalid
		}
		folder = phoneFileRoot{Path: view.Workspace, Writable: true}
		target = filepath.Join(phoneAttachmentFolder, in.Transfer, in.Name)
	case "save":
		folder, err = findPhoneRoot(roots, in.Root)
		if err != nil || !folder.Writable {
			return nil, fs.ErrPermission
		}
		target, err = phoneRel(in.Path)
		if err != nil || target == "." || in.Version == "" {
			return nil, fs.ErrInvalid
		}
	default:
		return nil, fs.ErrInvalid
	}
	root, err := openPhoneRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	meta := phoneTransferMeta{view.ID, in.Action, in.Root, target, in.Name, in.Version, in.Size}
	if err = os.MkdirAll(parent, 0700); err != nil {
		return nil, err
	}
	if in.Offset == 0 {
		prunePhoneTransfers(parent, dir)
		if _, err = os.Stat(metaPath); errors.Is(err, fs.ErrNotExist) {
			if err = os.MkdirAll(dir, 0700); err != nil {
				return nil, err
			}
			raw, _ := json.Marshal(meta)
			if err = os.WriteFile(metaPath, raw, 0600); err != nil {
				return nil, err
			}
		}
	}
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	var old phoneTransferMeta
	if err = json.Unmarshal(raw, &old); err != nil || old != meta {
		return nil, fileConflict()
	}
	done := filepath.Join(dir, "complete.json")
	if result, e := os.ReadFile(done); e == nil {
		var v map[string]any
		if json.Unmarshal(result, &v) != nil {
			return nil, fileConflict()
		}
		return v, nil
	}
	f, err := os.OpenFile(stage, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if in.Offset == info.Size() {
		if _, err = f.WriteAt(in.Data, in.Offset); err != nil {
			_ = f.Truncate(in.Offset)
			return nil, err
		}
	} else if in.Offset+int64(len(in.Data)) <= info.Size() {
		old := make([]byte, len(in.Data))
		if _, e := f.ReadAt(old, in.Offset); e != nil || !bytes.Equal(old, in.Data) {
			return nil, fileConflict()
		}
	} else {
		return nil, fileConflict()
	}
	offset := max(info.Size(), in.Offset+int64(len(in.Data)))
	out := map[string]any{"received": offset}
	if offset < in.Size {
		return out, nil
	}
	if in.Action == "upload" {
		if err = root.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return nil, err
		}
	}
	if err = checkPhoneFilePath(root, filepath.Dir(target)); err != nil {
		return nil, err
	}
	mode := os.FileMode(0600)
	if in.Action == "save" {
		info, e := root.Lstat(target)
		if e != nil {
			return nil, e
		}
		mode = info.Mode().Perm()
	}
	// Hash the staged bytes and return a content receipt. If publishing finished
	// before a lost response, identical bytes at the target are already complete.
	hash := sha256.New()
	if _, err = io.Copy(hash, f); err != nil {
		return nil, err
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err = publishPhoneFile(ctx, root, target, f, mode, in.Version); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			var problem *fileProblem
			if !errors.As(err, &problem) || problem.code != 409 {
				return nil, err
			}
		}
		dest, i, e := phoneRegularFile(root, target, "")
		if e != nil {
			return nil, err
		}
		defer dest.Close()
		h := sha256.New()
		if i.Size() != in.Size {
			return nil, err
		}
		if _, e = io.Copy(h, dest); e != nil || hex.EncodeToString(h.Sum(nil)) != digest {
			return nil, err
		}
	}
	stat, err := root.Stat(target)
	if err != nil {
		return nil, err
	}
	out["path"] = filepath.ToSlash(target)
	out["version"] = phoneFileVersion(stat)
	out["sha256"] = digest
	if in.Action == "upload" {
		out["reference"] = guestPath(filepath.Join(view.Workspace, target))
	}
	record, _ := json.Marshal(out)
	if err = os.WriteFile(done, record, 0600); err != nil {
		return nil, err
	}
	f.Close()
	_ = os.Remove(stage)
	return out, nil
}
func prunePhoneTransfers(parent, current string) {
	entries, e := os.ReadDir(parent)
	if e != nil {
		return
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, entry := range entries {
		d := filepath.Join(parent, entry.Name())
		if d == current || !entry.IsDir() || !mobileID(entry.Name()) {
			continue
		}
		i, e := os.Stat(filepath.Join(d, "payload"))
		if e != nil {
			i, e = entry.Info()
		}
		if e == nil && i.ModTime().Before(cutoff) {
			_ = os.RemoveAll(d)
		}
	}
}

// Accept a complete inline-code value or Markdown link destination from an
// assistant turn. A substring of prose (or a user-added path) grants nothing.
var phoneFileMarkdownRef = regexp.MustCompile("\x60([^\x60\r\n]+)\x60|\\[[^\\]\\n]*\\]\\(\\s*(?:<([^<>\\r\\n]+)>|([^()\\s]+))(?:\\s+\"[^\"\\n]*\")?\\s*\\)")

func phoneTranscriptReferences(text, ref string) bool {
	if ref == "" {
		return false
	}
	for _, match := range phoneFileMarkdownRef.FindAllStringSubmatch(text, -1) {
		for _, v := range match[1:] {
			if v == ref {
				return true
			}
		}
	}
	return false
}
