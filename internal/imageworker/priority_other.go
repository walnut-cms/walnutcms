//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package imageworker

func lowerPriority() {}
