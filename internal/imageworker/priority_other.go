//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package imageworker

import "os"

func lowerPriority() {}

func killed(*os.ProcessState) bool { return false }
