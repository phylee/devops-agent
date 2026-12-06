//go:build darwin

package main

/*
#cgo LDFLAGS: -framework Cocoa
void enableNativeFullscreen(void);
*/
import "C"

// enableNativeFullscreen 让主窗口声明原生全屏能力，修复 Wails 默认只支持缩放、
// 绿色按钮不进入全屏的问题。
func enableNativeFullscreen() {
	C.enableNativeFullscreen()
}
