//go:build windows

package engine

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32DLL           = windows.NewLazySystemDLL("shell32.dll")
	ole32DLL             = windows.NewLazySystemDLL("ole32.dll")
	procSHGetKnownFolder = shell32DLL.NewProc("SHGetKnownFolderPath")
	procCoTaskMemFree    = ole32DLL.NewProc("CoTaskMemFree")
)

// folderIDDocuments 是 FOLDERID_Documents {FDD39AD0-238F-46AF-ADB4-6C85480369C7}。
var folderIDDocuments = windows.GUID{
	Data1: 0xFDD39AD0,
	Data2: 0x238F,
	Data3: 0x46AF,
	Data4: [8]byte{0xAD, 0xB4, 0x6C, 0x85, 0x48, 0x03, 0x69, 0xC7},
}

// documentsDir 返回当前用户的「文档」目录（跟随系统重定向，如 D:\Data\Documents）。
func documentsDir() (string, error) {
	var p *uint16
	r, _, _ := procSHGetKnownFolder.Call(
		uintptr(unsafe.Pointer(&folderIDDocuments)),
		0,
		0,
		uintptr(unsafe.Pointer(&p)),
	)
	if r != 0 || p == nil {
		return "", os.ErrNotExist
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return windows.UTF16PtrToString(p), nil
}
