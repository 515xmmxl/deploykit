//go:build !windows

package install

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ensureUserPath 把目录追加到当前 shell 的启动文件；已存在则跳过。
func ensureUserPath(dir string) (bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, err
	}
	target := rcFile(home, filepath.Base(os.Getenv("SHELL")))
	marker := pathExportLine(dir)
	// 精确匹配追加过的整行，避免 /usr/local/bin 误匹配 /usr/local/bin2
	if data, err := os.ReadFile(target); err == nil && strings.Contains(string(data), marker) {
		return false, nil
	}

	f, err := os.OpenFile(target, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "\n# added by deploykit\n%s\n", marker); err != nil {
		return false, err
	}
	return true, nil
}

// pathExportLine 生成追加到 shell rc 的 PATH 导出行。
func pathExportLine(dir string) string {
	return fmt.Sprintf("export PATH=%q", dir+":$PATH")
}

// rcFile 按登录 shell 选择启动文件；未知 shell 用 POSIX 的 .profile。
func rcFile(home, shell string) string {
	return rcFileFor(home, shell, runtime.GOOS)
}

// rcFileFor 区分 macOS 与 Linux 的 bash：macOS 登录 bash 读 .bash_profile 而不是 .bashrc。
func rcFileFor(home, shell, goos string) string {
	switch shell {
	case "zsh":
		return filepath.Join(home, ".zshrc")
	case "bash":
		if goos == "darwin" {
			for _, name := range []string{".bash_profile", ".bash_login", ".profile"} {
				candidate := filepath.Join(home, name)
				if _, err := os.Stat(candidate); err == nil {
					return candidate
				}
			}
			return filepath.Join(home, ".bash_profile")
		}
		return filepath.Join(home, ".bashrc")
	default:
		return filepath.Join(home, ".profile")
	}
}
