// Package install 把 deploykit 自身所在目录写入用户 PATH，
// 让插件和终端都能直接调用 deploykit，而不必手工配置环境变量。
package install

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Run 把当前可执行文件所在目录加入用户 PATH；dryRun 只打印将要做的操作。
func Run(dryRun bool) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("定位当前可执行文件失败: %w", err)
	}
	// 通过软链调用时取真实路径，避免把链接所在目录写进 PATH
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)

	if dryRun {
		fmt.Printf("将把 %s 加入用户 PATH（--dry-run，未实际修改）\n", dir)
		return nil
	}

	changed, err := ensureUserPath(dir)
	if err != nil {
		return fmt.Errorf("写入用户 PATH 失败: %w", err)
	}
	if !changed {
		fmt.Printf("%s 已在用户 PATH 中，无需修改\n", dir)
		return nil
	}
	fmt.Printf("已把 %s 加入用户 PATH\n", dir)
	fmt.Println("重新打开终端后可用；Orca 需要完全退出（含托盘）再启动才能读到新 PATH")
	return nil
}

// containsPath 判断目录是否已在 PATH 列表里，忽略大小写与尾部斜杠，避免重复追加。
func containsPath(list, dir string) bool {
	want := strings.TrimRight(dir, `\/`)
	for _, item := range strings.Split(list, string(os.PathListSeparator)) {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.EqualFold(strings.TrimRight(item, `\/`), want) {
			return true
		}
	}
	return false
}
