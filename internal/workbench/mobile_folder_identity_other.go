//go:build !darwin && !linux

package workbench

import "os"

func mobileDirIdentity(os.FileInfo) string { return "" }
