package workbench

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type previewVideoState struct {
	mu         sync.Mutex
	current    string
	lastFailed string
	failedAt   time.Time
}

// Select a demuxer by both extension and signature. We pass only an already
// opened, authorized file descriptor and never a URL or a caller-supplied option.
func videoInputFormat(f *os.File, name string) string {
	h := make([]byte, 16)
	n, _ := f.ReadAt(h, 0)
	if n < 12 {
		return ""
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".mov", ".m4v":
		if string(h[4:8]) == "ftyp" || string(h[4:8]) == "moov" || string(h[4:8]) == "mdat" {
			return "mov"
		}
	case ".avi":
		if string(h[:4]) == "RIFF" && string(h[8:12]) == "AVI " {
			return "avi"
		}
	case ".mkv", ".webm":
		if string(h[:4]) == "\x1aE\xdf\xa3" {
			return "matroska"
		}
	case ".flv":
		if string(h[:3]) == "FLV" {
			return "flv"
		}
	case ".ogv", ".ogg":
		if string(h[:4]) == "OggS" {
			return "ogg"
		}
	case ".wmv", ".asf":
		if string(h[:4]) == "\x30\x26\xb2\x75" {
			return "asf"
		}
	case ".mpg", ".mpeg":
		if string(h[:3]) == "\x00\x00\x01" {
			return "mpeg"
		}
	case ".ts", ".mts", ".m2ts":
		return "mpegts"
	}
	return ""
}
func mobileFFmpeg() string {
	for _, p := range []string{"/opt/homebrew/opt/ffmpeg-full/bin/ffmpeg", "/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg", "/usr/bin/ffmpeg"} {
		if st, e := os.Stat(p); e == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0 {
			return p
		}
	}
	return ""
}
func videoCacheKey(path string, st fs.FileInfo) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(path+"\x00"+mobileDirIdentity(st)+"\x00"+phoneFileVersion(st))))
}
func (s *Server) compatiblePhoneVideo(ctx context.Context, root *os.Root, p, absolute string, in phoneFileRequest, st fs.FileInfo) (any, error) {
	if in.Version == "" || in.Version != phoneFileVersion(st) {
		return nil, fileConflict()
	}
	key := videoCacheKey(absolute, st)
	dir := filepath.Join(s.profile, "phone-video-previews")
	path := filepath.Join(dir, key+".mp4")
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		info, e := f.Stat()
		if e != nil || !info.Mode().IsRegular() {
			return nil, fs.ErrInvalid
		}
		if in.Action == "video" || in.Action == "stat" {
			return map[string]any{"ready": true, "name": st.Name() + ".mp4", "size": info.Size(), "version": in.Version}, nil
		}
		if in.Action != "read" || in.Offset < 0 || in.Offset > info.Size() {
			return nil, fs.ErrInvalid
		}
		data := make([]byte, min(info.Size()-in.Offset, phoneDownloadChunk))
		if _, e = f.ReadAt(data, in.Offset); e != nil && len(data) > 0 {
			return nil, e
		}
		return map[string]any{"data": data, "size": info.Size(), "version": in.Version}, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if in.Action != "video" {
		return nil, fs.ErrNotExist
	}
	state := &s.previewVideo
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.current == key {
		return map[string]bool{"ready": false}, nil
	}
	if state.current != "" {
		return nil, &fileProblem{409, "电脑正在准备另一个视频，请稍后重试。"}
	}
	if state.lastFailed == key && time.Since(state.failedAt) < time.Minute {
		return nil, &fileProblem{415, "电脑无法转换此视频，请下载原文件。"}
	}
	exe := mobileFFmpeg()
	if exe == "" {
		return nil, &fileProblem{415, "电脑需要安装 FFmpeg 才能转换此编码。"}
	}
	f, _, e := phoneRegularFile(root, p, in.Version)
	if e != nil {
		return nil, e
	}
	format := videoInputFormat(f, st.Name())
	if format == "" {
		f.Close()
		return nil, fs.ErrInvalid
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		f.Close()
		return nil, err
	}
	state.current = key
	go func() {
		defer f.Close()
		// Scope the worker to the unlocked account and the paired phone's lease.
		epoch, _ := ctx.Value(accountEpochKey{}).(context.Context)
		if epoch == nil {
			epoch = s.lifetimeContext()
		}
		job, cancel := context.WithTimeout(epoch, 15*time.Minute)
		defer cancel()
		err := renderPhoneVideo(job, exe, format, f, dir, path)
		state.mu.Lock()
		state.current = ""
		if err != nil {
			state.lastFailed = key
			state.failedAt = time.Now()
		}
		state.mu.Unlock()
	}()
	return map[string]bool{"ready": false}, nil
}

type previewOutput struct {
	io.Writer
	remaining int64
}

func (w *previewOutput) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, errors.New("preview size exceeded")
	}
	n, e := w.Writer.Write(p)
	w.remaining -= int64(n)
	return n, e
}
func renderPhoneVideo(ctx context.Context, exe, format string, input *os.File, dir, path string) error {
	// Prune only our generated preview directory, keeping the most recent 24 hours.
	entries, _ := os.ReadDir(dir)
	var total int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		st, e := entry.Info()
		if e != nil {
			continue
		}
		if time.Since(st.ModTime()) > 24*time.Hour {
			os.Remove(filepath.Join(dir, entry.Name()))
			continue
		}
		total += st.Size()
	}
	if total >= 2<<30 {
		return errors.New("preview cache full")
	}
	out, err := os.CreateTemp(dir, ".partial-")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	cmd := exec.CommandContext(ctx, exe, "-nostdin", "-v", "error", "-max_alloc", "268435456", "-threads", "2", "-protocol_whitelist", "fd,pipe", "-f", format, "-fd", "3", "-i", "fd:", "-map", "0:v:0", "-map", "0:a:0?", "-map_metadata", "-1", "-map_chapters", "-1", "-sn", "-dn", "-vf", "scale='min(1280,iw)':-2,format=yuv420p", "-c:v", "libx264", "-preset", "veryfast", "-threads", "2", "-c:a", "aac", "-movflags", "frag_keyframe+empty_moov", "-f", "mp4", "pipe:1")
	cmd.ExtraFiles = []*os.File{input}
	cmd.Stdout = &previewOutput{out, min(1<<30, (2<<30)-total)}
	if err = cmd.Run(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	return os.Rename(out.Name(), path)
}
