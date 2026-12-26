//go:build !windows

package install

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ensureUserPath 把目录追加到当前 shell 的启动文件；已存在则跳过。
func ensureUserPath(dir string) (bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, err
	}
	target := rcFile(home, filepath.Base(os.Getenv("SHELL")))
	if data, err := os.ReadFile(target); err == nil && strings.Contains(string(data), dir) {
		return false, nil
	}

	f, err := os.OpenFile(target, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "\n# added by deploykit\nexport PATH=%q\n", dir+":$PATH"); err != nil {
		return false, err
	}
	return true, nil
}

// rcFile 按登录 shell 选择启动文件；未知 shell 用 POSIX 的 .profile。
func rcFile(home, shell string) string {
	switch shell {
	case "zsh":
		return filepath.Join(home, ".zshrc")
	case "bash":
		return filepath.Join(home, ".bashrc")
	default:
		return filepath.Join(home, ".profile")
	}
}
