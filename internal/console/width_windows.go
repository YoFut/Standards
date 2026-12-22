//go:build windows

package console

import (
	"os"
	"syscall"
	"unsafe"
)

type consoleCoord struct {
	X int16
	Y int16
}

type consoleRect struct {
	Left   int16
	Top    int16
	Right  int16
	Bottom int16
}

type consoleScreenBufferInfo struct {
	Size              consoleCoord
	CursorPosition    consoleCoord
	Attributes        uint16
	Window            consoleRect
	MaximumWindowSize consoleCoord
}

var procGetConsoleScreenBufferInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleScreenBufferInfo")

// terminalWidth 通过 Windows Console API 读取可见窗口宽度。
func terminalWidth(f *os.File) int {
	var info consoleScreenBufferInfo
	r1, _, _ := procGetConsoleScreenBufferInfo.Call(f.Fd(), uintptr(unsafe.Pointer(&info)))
	if r1 == 0 {
		return 0
	}
	w := int(info.Window.Right-info.Window.Left) + 1
	if w <= 0 {
		return 0
	}
	return w
}
