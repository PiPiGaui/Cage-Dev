package workbench

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCompatibleVideoReadsAuthorizedDescriptor(t *testing.T) {
	exe := mobileFFmpeg()
	if exe == "" {
		t.Skip("FFmpeg not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	d := t.TempDir()
	src, dst := filepath.Join(d, "fixture.avi"), filepath.Join(d, "preview.mp4")
	if err := exec.CommandContext(ctx, exe, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=c=blue:s=64x48:r=4", "-frames:v", "4", "-c:v", "mpeg4", src).Run(); err != nil {
		t.Skip("no usable video fixture encoder")
	}
	f, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	format := videoInputFormat(f, f.Name())
	if format != "avi" {
		t.Fatal("wrong demuxer")
	}
	if err = renderPhoneVideo(ctx, exe, format, f, d, dst); err != nil {
		t.Fatal(err)
	}
	mp4, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer mp4.Close()
	if videoInputFormat(mp4, mp4.Name()) != "mov" {
		t.Fatal("not MP4")
	}
}
