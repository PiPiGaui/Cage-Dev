package workbench

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/sylvinus/agent-vm/internal/cliconversation"
	"github.com/sylvinus/agent-vm/internal/transfermeta"
)

// Message bytes stay in the paired host's memory until the CLI takes them on
// stdin. They are never published as files in the user's shared project.
type phoneMessageAttachment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MIMEType  string `json:"mime_type"`
	Size      int64  `json:"size"`
	ModelMIME string `json:"-"`
	ModelData []byte `json:"-"`
	Data      []byte `json:"-"`
}

type phoneAttachmentKey struct{ peer, session, transfer string }
type phoneAttachmentSlot struct {
	phoneMessageAttachment
	epoch     context.Context
	expires   *time.Timer
	stopEpoch func() bool
}
type phoneAttachmentCache struct {
	mu    sync.Mutex
	files map[phoneAttachmentKey]*phoneAttachmentSlot
	used  int64
}

const (
	phoneMessageMetadataPolicy = "transfermeta-v1"
	// Bound live memory while accepting concurrent authenticated transfers.
	phoneMessageFileLimit  = 64 << 20
	phoneMessageCacheLimit = 256 << 20
	phoneMessageLifetime   = 30 * time.Minute
)

type phoneAttachmentChunk struct {
	ID     string `json:"transfer"`
	Name   string `json:"name"`
	MIME   string `json:"mime_type"`
	Size   int64  `json:"size"`
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
}

// Providers disagree on MIME for source files (for example .ts is also a
// video extension). Native image/document formats are checked against their
// contents at send time; plain text candidates must pass full-text validation.
func phoneAttachmentMIME(name, kind string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".pdf":
		return "application/pdf"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case ".csv":
		return "text/csv"
	case ".json":
		return "application/json"
	case ".md", ".markdown":
		return "text/markdown"
	case ".txt", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".cts", ".go", ".py", ".sh",
		".jsonl", ".yaml", ".yml", ".toml", ".xml", ".html", ".css", ".cfg", ".ini", ".conf", ".log":
		return "text/plain"
	}
	value, _, _ := mime.ParseMediaType(kind)
	if value == "" || value == "application/octet-stream" {
		value, _, _ = mime.ParseMediaType(mime.TypeByExtension(ext))
	}
	if nativePhoneMIME(value) || strings.HasPrefix(value, "image/") || strings.HasPrefix(value, "video/") || strings.HasPrefix(value, "audio/") {
		return value
	}
	// Extensionless documents and vendor-specific code/configuration MIME
	// types may be text. This is a candidate, not permission to forward bytes.
	return "text/plain"
}

func (cache *phoneAttachmentCache) drop(key phoneAttachmentKey, slot *phoneAttachmentSlot) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.files[key] == slot {
		delete(cache.files, key)
		cache.used -= slot.Size
		slot.expires.Stop()
		slot.stopEpoch()
	}
}

func (cache *phoneAttachmentCache) append(epoch context.Context, key phoneAttachmentKey, chunk phoneAttachmentChunk) (int, error) {
	if epoch == nil || epoch.Err() != nil {
		return 0, errors.New("此次连接已结束")
	}
	if !mobileID(chunk.ID) || !phoneHostName(chunk.Name) || chunk.Size <= 0 || chunk.Size > phoneMessageFileLimit ||
		chunk.Offset < 0 || chunk.Offset > chunk.Size || len(chunk.Data) == 0 || len(chunk.Data) > phoneUploadChunk ||
		int64(len(chunk.Data)) > chunk.Size-chunk.Offset {
		return 0, errors.New("附件为空、过大或分块无效")
	}
	kind := phoneAttachmentMIME(chunk.Name, chunk.MIME)
	if !nativePhoneMIME(kind) {
		return 0, errors.New("该文件类型暂不能作为原生消息附件发送")
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if epoch.Err() != nil {
		return 0, errors.New("此次连接已结束")
	}
	slot := cache.files[key]
	if slot == nil {
		if chunk.Offset != 0 || cache.used+chunk.Size > phoneMessageCacheLimit || len(cache.files) >= 256 {
			return 0, errors.New("附件缓存不可用，请稍后重新发送")
		}
		if cache.files == nil {
			cache.files = make(map[phoneAttachmentKey]*phoneAttachmentSlot)
		}
		slot = &phoneAttachmentSlot{phoneMessageAttachment: phoneMessageAttachment{ID: chunk.ID, Name: chunk.Name, MIMEType: kind, Size: chunk.Size}, epoch: epoch}
		slot.expires = time.AfterFunc(phoneMessageLifetime, func() { cache.drop(key, slot) })
		slot.stopEpoch = context.AfterFunc(epoch, func() { cache.drop(key, slot) })
		cache.files[key] = slot
		cache.used += chunk.Size
	}
	if slot.epoch != epoch || slot.Size != chunk.Size || slot.Name != chunk.Name || slot.MIMEType != kind {
		return 0, errors.New("本次附件标识已变化")
	}
	end := int(chunk.Offset) + len(chunk.Data)
	switch {
	case int(chunk.Offset) == len(slot.Data):
		slot.Data = append(slot.Data, chunk.Data...)
	case end <= len(slot.Data) && bytes.Equal(slot.Data[chunk.Offset:end], chunk.Data):
	default:
		return 0, errors.New("附件分块不同步，请重试")
	}
	slot.expires.Reset(phoneMessageLifetime)
	return len(slot.Data), nil
}

func nativePhoneMIME(kind string) bool {
	switch kind {
	case "application/pdf", "image/jpeg", "image/png", "image/gif", "image/webp", "text/plain", "text/markdown", "text/csv", "application/json", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return true
	}
	return false
}
func (s *Server) phoneMessagePeer(r *http.Request) string {
	s.phones.mu.Lock()
	defer s.phones.mu.Unlock()
	return s.phones.matchPhoneLocked(r).peer()
}
func (s *Server) stagePhoneMessageFile(w http.ResponseWriter, r *http.Request) {
	if !s.devPhoneAccess(r) {
		http.Error(w, "需要当前配对手机的连接", http.StatusForbidden)
		return
	}
	view, _, ok := s.authorizedMobileSessionRecord(w, r)
	if !ok {
		return
	}
	if view.Archived {
		http.Error(w, "此会话已归档", http.StatusGone)
		return
	}
	var in phoneAttachmentChunk
	if !readJSON(w, r, &in, 72<<10) {
		return
	}
	peer := s.phoneMessagePeer(r)
	if peer == "" {
		http.Error(w, "当前设备配对已结束", 403)
		return
	}
	epoch, _ := r.Context().Value(accountEpochKey{}).(context.Context)
	n, err := s.phoneAttachmentCache.append(epoch, phoneAttachmentKey{peer, view.ID, in.ID}, in)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	jsonReply(w, map[string]any{"received": n, "attachment_id": in.ID, "metadata_policy": phoneMessageMetadataPolicy})
}

func (s *Server) loadPhoneMessageAttachments(r *http.Request, view mobileSession, ids []string) ([]phoneMessageAttachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	peer := s.phoneMessagePeer(r)
	epoch, _ := r.Context().Value(accountEpochKey{}).(context.Context)
	if peer == "" || epoch == nil || epoch.Err() != nil {
		return nil, errors.New("当前手机连接已结束")
	}
	cache := &s.phoneAttachmentCache
	cache.mu.Lock()
	files := make([]phoneMessageAttachment, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	var total int64
	for _, id := range ids {
		slot := cache.files[phoneAttachmentKey{peer, view.ID, id}]
		if !mobileID(id) || seen[id] || slot == nil || slot.epoch != epoch || int64(len(slot.Data)) != slot.Size {
			cache.mu.Unlock()
			return nil, errors.New("未收到本会话的完整附件，请重新发送")
		}
		total += slot.Size
		if total > phoneMessageFileLimit {
			cache.mu.Unlock()
			return nil, fmt.Errorf("单条消息附件总量超过 %d MiB", phoneMessageFileLimit>>20)
		}
		seen[id] = true
		files = append(files, slot.phoneMessageAttachment)
	}
	cache.mu.Unlock()
	options := s.transferOptions()
	var modelBytes int64
	for i := range files {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		if err := files[i].prepareModelData(options); err != nil {
			return nil, err
		}
		modelBytes += int64(len(files[i].ModelData))
		if modelBytes > phoneMessageFileLimit {
			return nil, errors.New("处理后的附件总量超过单条消息容量")
		}
	}
	return files, nil
}

// Use the same format-aware metadata policy as desktop uploads. Clean after
// binding the uploaded bytes to their phone, account and conversation, before
// either the CLI receives bytes or the Office converter extracts document text.
func (a *phoneMessageAttachment) prepareModelData(options transfermeta.Options) error {
	clean, err := transfermeta.SanitizeBytes(a.Name, a.Data, options)
	if err != nil {
		return err
	}
	if len(clean) > phoneMessageFileLimit {
		return errors.New("处理后的附件超过单条消息容量")
	}
	switch {
	case strings.HasPrefix(a.MIMEType, "image/") || a.MIMEType == "application/pdf":
		if http.DetectContentType(clean) != a.MIMEType {
			return errors.New("文件内容与附件格式不一致")
		}
		a.ModelMIME, a.ModelData = a.MIMEType, clean
	case strings.HasPrefix(a.MIMEType, "text/") || a.MIMEType == "application/json":
		text, err := phoneTextContent(clean)
		if err != nil {
			return err
		}
		a.ModelMIME, a.ModelData = "text/plain", text
	default:
		if http.DetectContentType(clean) != "application/zip" || phoneAttachmentMIME(a.Name, "") != a.MIMEType {
			return errors.New("Office 文档内容、文件名与附件格式不一致")
		}
		stream := bytes.NewReader(clean)
		var result strings.Builder
		for index := 0; ; index++ {
			part, err := readPhoneOfficePart(stream, int64(len(clean)), a.Name, index)
			if err != nil {
				return err
			}
			names := part["parts"].([]string)
			if part["truncated"] == true || len(names) > 128 {
				return errors.New("文档内容过大，无法完整提取")
			}
			result.WriteString(names[index] + "\n")
			for _, row := range part["rows"].([][]string) {
				result.WriteString(strings.Join(row, "\t") + "\n")
			}
			if result.Len() > officeXMLBudget {
				return errors.New("文档文字超过可处理大小")
			}
			if index+1 == len(names) {
				break
			}
		}
		a.ModelMIME, a.ModelData = "text/plain", []byte(result.String())
	}
	a.Data = nil // Raw source belongs only to the private, expiring transfer cache.
	return nil
}

// Text may contain dates, time zones or coordinates as user content. Preserve
// it verbatim, only transcoding explicitly BOM-marked UTF-16 for the CLI.
func phoneTextContent(data []byte) ([]byte, error) {
	bad := errors.New("此文件不是支持的文本附件；请选择 UTF-8 或带 BOM 的 UTF-16 文本")
	if len(data) >= 2 && (bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff})) {
		var order binary.ByteOrder = binary.BigEndian
		if data[0] == 0xff {
			order = binary.LittleEndian
		}
		if len(data)%2 != 0 {
			return nil, bad
		}
		var buf bytes.Buffer
		for pos := 2; pos < len(data); pos += 2 {
			r := rune(order.Uint16(data[pos:]))
			if utf16.IsSurrogate(r) {
				if pos+4 > len(data) {
					return nil, bad
				}
				r = utf16.DecodeRune(r, rune(order.Uint16(data[pos+2:])))
				if r == utf8.RuneError {
					return nil, bad
				}
				pos += 2
			}
			if buf.Len()+utf8.RuneLen(r) > phoneMessageFileLimit {
				return nil, errors.New("转换为 UTF-8 后附件超过单条消息容量")
			}
			buf.WriteRune(r)
		}
		data = buf.Bytes()
	}
	if !utf8.Valid(data) {
		return nil, bad
	}
	detected := http.DetectContentType(data)
	if !strings.HasPrefix(detected, "text/") && detected != "application/octet-stream" {
		return nil, bad
	}
	for _, ch := range data {
		if ch < 0x20 && ch != '\t' && ch != '\n' && ch != '\r' && ch != '\f' && ch != 0x1b {
			return nil, bad
		}
	}
	return data, nil
}

// Construct CLI input exclusively from the processed body; there is no raw
// default when an attachment has not passed the transfer policy.
func (a phoneMessageAttachment) nativeContent() cliconversation.Attachment {
	return cliconversation.Attachment{Name: a.Name, MIMEType: a.ModelMIME, Data: a.ModelData}
}
