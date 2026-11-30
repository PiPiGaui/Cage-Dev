package workbench

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"

	"github.com/sylvinus/agent-vm/internal/paths"
)

// Pairing and the active account epoch authorize phone operations.
func (s *Server) devPhoneAccess(r *http.Request) bool {
	return s.pairedActionPhone(r) != nil
}

func (s *Server) mobileProjectFolders(w http.ResponseWriter, r *http.Request) {
	if !s.devPhoneAccess(r) {
		http.Error(w, "需从已配对手机进入", 403)
		return
	}
	var in struct{ Action, Root, Directory, Name string }
	if !readJSON(w, r, &in) {
		return
	}
	roots, err := phoneRoots("")
	if err != nil {
		requestError(w, err)
		return
	}
	if in.Action == "roots" {
		jsonReply(w, map[string]any{"roots": roots})
		return
	}
	folder, err := findPhoneRoot(roots, in.Root)
	if err != nil {
		http.Error(w, "目录位置无效，请重新选择", 400)
		return
	}
	dir, err := phoneRel(in.Directory)
	if err != nil {
		http.Error(w, "目录路径无效", 400)
		return
	}
	root, err := openPhoneRoot(folder)
	if err != nil {
		requestError(w, err)
		return
	}
	defer root.Close()
	real, err := filepath.EvalSymlinks(filepath.Join(folder.Path, dir))
	if err != nil || !paths.Equal(real, filepath.Join(folder.Path, dir)) {
		http.Error(w, "目录不存在或路径已变化", 409)
		return
	}
	if in.Action == "list" {
		contents, e := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
		if e != nil {
			http.Error(w, "无法读取目录", 400)
			return
		}
		names := []string{}
		for _, v := range contents {
			if v.IsDir() && phoneHostName(v.Name()) {
				names = append(names, v.Name())
			}
		}
		sort.Strings(names)
		jsonReply(w, map[string]any{"directories": names})
		return
	}
	if in.Action != "create" && in.Action != "share" {
		http.Error(w, "无效操作", 400)
		return
	}
	if !s.op.TryLock() {
		http.Error(w, "另一项操作正在进行", 409)
		return
	}
	defer s.op.Unlock()
	s.mu.Lock()
	ready := s.ready && !s.closing
	s.mu.Unlock()
	if !ready || s.busy() {
		http.Error(w, "请先启动环境", 409)
		return
	}
	if in.Action == "create" {
		if !phoneHostName(in.Name) {
			http.Error(w, "新文件夹名称无效", 400)
			return
		}
		dir = filepath.Join(dir, in.Name)
		if err = root.Mkdir(dir, 0700); err != nil {
			http.Error(w, "无法创建目录，可能已存在同名文件夹", 409)
			return
		}
		real = filepath.Join(folder.Path, dir)
	}
	st, err := root.Stat(dir)
	if err != nil || !st.IsDir() {
		http.Error(w, "请选择文件夹", 400)
		return
	}
	checked, e := filepath.EvalSymlinks(real)
	hostSt, se := os.Stat(real)
	if e != nil || se != nil || !paths.Equal(checked, real) || !os.SameFile(hostSt, st) {
		http.Error(w, "目录位置已变化，请重新选择", 409)
		return
	}
	workspace, err := s.connectProject(real, true)
	if err != nil {
		s.projectConnectionError(w, err)
		return
	}
	jsonReply(w, map[string]string{"workspace": workspace})
}

func (s *Server) devFolderRoutes(mux routeRegistrar) {
	mux.HandleFunc("POST /api/mobile/cli/project-folders", s.mobileProjectFolders)
}
