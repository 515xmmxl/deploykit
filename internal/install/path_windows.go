//go:build windows

package install

import (
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// ensureUserPath 把目录追加到用户级 PATH（HKCU\Environment）。
// 只改用户变量而不是进程 PATH，避免把系统路径冗余写进用户变量造成膨胀。
func ensureUserPath(dir string) (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer key.Close()

	current := ""
	valueType := uint32(registry.SZ)
	// 直接读原始字节而不是 GetStringValue，避免 REG_EXPAND_SZ 里的 %VAR% 被提前展开；
	// 注意返回值是 UTF-16LE 字节，必须解码，否则字符串里会混入 \x00 导致写回失败
	buf := make([]byte, 64*1024)
	if n, typ, err := key.GetValue("Path", buf); err == nil {
		current = windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[0])), n/2))
		valueType = typ
	} else if err != registry.ErrNotExist {
		return false, err
	}
	if containsPath(current, dir) {
		return false, nil
	}

	updated := strings.TrimRight(current, ";")
	if updated != "" {
		updated += ";"
	}
	updated += dir

	// 原值若是 REG_EXPAND_SZ（含 %VAR%），必须按同类型写回，否则变量不再展开
	if valueType == registry.EXPAND_SZ {
		err = key.SetExpandStringValue("Path", updated)
	} else {
		err = key.SetStringValue("Path", updated)
	}
	if err != nil {
		return false, err
	}
	broadcastEnvironmentChange()
	return true, nil
}

// broadcastEnvironmentChange 通知资源管理器等进程重新读取环境变量，
// 已运行的进程（如 Orca）不会因此更新，仍需重启。
func broadcastEnvironmentChange() {
	const (
		hwndBroadcast   = 0xffff
		wmSettingChange = 0x001A
		smtoAbortIfHung = 0x0002
	)
	name, err := syscall.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	var result uintptr
	syscall.NewLazyDLL("user32.dll").NewProc("SendMessageTimeoutW").Call(
		hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(name)), smtoAbortIfHung, 5000, uintptr(unsafe.Pointer(&result)),
	)
}
