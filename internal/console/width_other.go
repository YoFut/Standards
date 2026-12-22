//go:build !windows && !linux

package console

import "os"

// terminalWidth 在未知终端平台上回退到环境变量/默认宽度。
func terminalWidth(f *os.File) int { return 0 }
