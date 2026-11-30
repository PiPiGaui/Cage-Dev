package workbench

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestPhoneFolderNavigationUsesDesktopLocations(t *testing.T) {
	_, view, project, home := testPhoneFiles(t)
	roots, err := phoneRoots(view.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) < 3 || project.ID != "project" || home.ID != "home" || roots[2].ID != "computer" {
		t.Fatalf("unexpected locations: %#v", roots)
	}
	for _, location := range roots[:2] {
		if location.Parent == nil {
			t.Fatal("missing parent for", location.Name)
		}
		base, err := findPhoneRoot(roots, location.Parent.Root)
		if err != nil || filepath.Clean(filepath.Join(base.Path, filepath.FromSlash(location.Parent.Path))) != filepath.Dir(location.Path) {
			t.Fatalf("wrong parent for %s", location.Name)
		}
	}
	for _, path := range []string{"../x", "sub/../../other", "/etc", "a\\b"} {
		if _, err := phoneRel(path); err == nil {
			t.Fatalf("accepted malformed path %q", path)
		}
	}
	if _, err := phoneRel(".config/user.cfg"); err != nil {
		t.Fatal("ordinary hidden path rejected", err)
	}
}
func TestDevPhoneControlsRequireTrust(t *testing.T) {
	s := testServer(t)
	for _, handler := range []http.HandlerFunc{s.mobileProjectFolders, s.mobileShell, s.mobileHostPlugins, s.mobileHostApproval, s.mobileSessionControls, s.mobileSessionFiles, s.handleUSB} {
		r := httptest.NewRequest("POST", "/api/mobile/cli/tests", io.NopCloser(bytes.NewBufferString("{}")))
		r = r.WithContext(context.WithValue(r.Context(), accountEpochKey{}, context.Background()))
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != 403 {
			t.Fatalf("unpaired access got %d", w.Code)
		}
	}
}

func TestUSBDesktopRejectsUntrustedView(t *testing.T) {
	s := testServer(t)
	for _, action := range []string{"list", "attach", "detach"} {
		r := httptest.NewRequest("POST", "/api/usb-devices", bytes.NewBufferString(`{"action":"`+action+`"}`))
		w := httptest.NewRecorder()
		s.handleUSB(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("untrusted desktop %s returned %d", action, w.Code)
		}
	}
}
