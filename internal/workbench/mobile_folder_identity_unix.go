//go:build darwin || linux

package workbench

import (
	"fmt"
	"os"
	"syscall"
)

func mobileDirIdentity(info os.FileInfo) string {
	if info == nil {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%x:%x", st.Dev, st.Ino)
}
