package mobilelink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// Local, cookie-authenticated HTTP Range endpoint for WebKit, Android WebView
// and the platform file exporter. Every chunk rechecks authorization on the host.
type phoneReadArgs struct {
	Variant   string `json:"variant,omitempty"`
	Action    string `json:"action"`
	Root      string `json:"root,omitempty"`
	Path      string `json:"path,omitempty"`
	Reference string `json:"reference,omitempty"`
	Offset    int64  `json:"offset,omitempty"`
	Version   string `json:"version,omitempty"`
}
type phoneFileReader struct {
	ctx              context.Context
	client           OperationClient
	route            string
	args             phoneReadArgs
	size, pos, start int64
	buf              []byte
}

func (f *phoneFileReader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += f.pos
	case io.SeekEnd:
		offset += f.size
	default:
		return 0, errors.New("invalid seek")
	}
	if offset < 0 || offset > f.size {
		return 0, errors.New("invalid seek")
	}
	f.pos = offset
	return offset, nil
}
func (f *phoneFileReader) Read(out []byte) (int, error) {
	if len(out) == 0 {
		return 0, nil
	}
	if f.pos >= f.size {
		return 0, io.EOF
	}
	if f.buf == nil || f.pos < f.start || f.pos >= f.start+int64(len(f.buf)) {
		a := f.args
		a.Action = "read"
		a.Offset = f.pos
		body, _ := json.Marshal(a)
		resp, e := f.client.Do(f.ctx, http.MethodPost, f.route, body)
		if e != nil || resp.Status != 200 {
			return 0, errors.New("file read interrupted")
		}
		var c struct {
			Size    int64
			Version string
			Data    []byte
		}
		if e = json.Unmarshal(resp.Body, &c); e != nil || c.Size != f.size || c.Version != f.args.Version || len(c.Data) == 0 || int64(len(c.Data)) > f.size-f.pos {
			return 0, errors.New("file changed during transfer")
		}
		f.start = f.pos
		f.buf = c.Data
	}
	n := copy(out, f.buf[f.pos-f.start:])
	f.pos += int64(n)
	return n, nil
}
func (b *Browser) serveProjectFile(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("session")
	a := phoneReadArgs{Action: "stat", Root: q.Get("root"), Path: q.Get("path"), Reference: q.Get("reference"), Version: q.Get("version")}
	a.Variant = q.Get("variant")
	if a.Variant != "" && a.Variant != "mp4" {
		http.Error(w, "Invalid preview", 400)
		return
	}
	if (id != "workspace" && !epochID.MatchString(id)) || a.Version == "" || len(r.URL.RawQuery) > 16384 || ((a.Root == "" || a.Path == "") == (a.Reference == "")) {
		http.Error(w, "Invalid file reference", 400)
		return
	}
	route := "/api/mobile/cli/sessions/" + id + "/files"
	if id == "workspace" {
		route = "/api/mobile/cli/file-browser"
	}
	body, _ := json.Marshal(a)
	result, e := b.files.Do(r.Context(), http.MethodPost, route, body)
	if e != nil {
		http.Error(w, "Connection interrupted", 502)
		return
	}
	if result.Status != 200 {
		http.Error(w, "File unavailable", result.Status)
		return
	}
	var st struct {
		Name, Version string
		Size          int64
	}
	if json.Unmarshal(result.Body, &st) != nil || st.Size < 0 || st.Version != a.Version {
		http.Error(w, "File changed", 409)
		return
	}
	f := &phoneFileReader{ctx: r.Context(), client: b.files, route: route, args: a, size: st.Size}
	head := make([]byte, min(512, st.Size))
	if len(head) > 0 {
		if _, e := io.ReadFull(f, head); e != nil {
			http.Error(w, "File unavailable", 409)
			return
		}
	}
	_, _ = f.Seek(0, io.SeekStart)
	// Never serve project HTML, SVG or JavaScript as active content at the
	// authenticated UI origin. Only sniffed raster images and media may be inline.
	sniffed := http.DetectContentType(head)
	kind := "application/octet-stream"
	switch strings.ToLower(filepath.Ext(st.Name)) {
	case ".jpeg", ".jpg":
		if sniffed == "image/jpeg" {
			kind = sniffed
		}
	case ".png":
		if sniffed == "image/png" {
			kind = sniffed
		}
	case ".gif":
		if sniffed == "image/gif" {
			kind = sniffed
		}
	case ".webp":
		if sniffed == "image/webp" {
			kind = sniffed
		}
	case ".mp4", ".m4v", ".mov":
		if len(head) >= 12 && bytes.Equal(head[4:8], []byte("ftyp")) {
			kind = "video/mp4"
			if bytes.Equal(head[8:12], []byte("qt  ")) {
				kind = "video/quicktime"
			}
		}
	case ".webm", ".mkv":
		if bytes.HasPrefix(head, []byte{0x1a, 0x45, 0xdf, 0xa3}) {
			kind = "video/webm"
		}
	case ".ogv", ".ogg":
		if bytes.HasPrefix(head, []byte("OggS")) {
			kind = "video/ogg"
		}
	}
	disposition := "attachment"
	if kind != "application/octet-stream" && q.Get("inline") == "1" {
		disposition = "inline"
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": st.Name}))
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", kind)
	w.Header().Set("ETag", `"`+st.Version+`"`)
	http.ServeContent(w, r, st.Name, time.Time{}, f)
}
