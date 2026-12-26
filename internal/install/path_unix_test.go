//go:build !windows

package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureUserPathIdempotentAndExact(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/bash")

	dir := "/opt/deploykit"
	changed, err := ensureUserPath(dir)
	if err != nil {
		t.Fatalf("写入 PATH 失败: %v", err)
	}
	if !changed {
		t.Fatal("首次应修改 rc 文件")
	}
	target := rcFile(home, "bash")
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("读取 rc 文件失败: %v", err)
	}
	if !strings.Contains(string(data), pathExportLine(dir)) {
		t.Fatalf("rc 文件应包含导出行:\n%s", data)
	}

	changed, err = ensureUserPath(dir)
	if err != nil {
		t.Fatalf("二次写入失败: %v", err)
	}
	if changed {
		t.Fatal("已存在时不应重复写入")
	}

	// 仅有相似前缀（/opt/deploykit2）时不能被误判为已包含 /opt/deploykit
	otherHome := t.TempDir()
	t.Setenv("HOME", otherHome)
	otherTarget := rcFile(otherHome, "bash")
	similar := pathExportLine("/opt/deploykit2")
	if err := os.WriteFile(otherTarget, []byte(similar+"\n"), 0o644); err != nil {
		t.Fatalf("写入 rc 文件失败: %v", err)
	}
	changed, err = ensureUserPath("/opt/deploykit")
	if err != nil {
		t.Fatalf("写入 PATH 失败: %v", err)
	}
	if !changed {
		t.Fatal("相似路径不应被误判为已存在")
	}
}

func TestPathExportLine(t *testing.T) {
	got := pathExportLine("/opt/deploykit")
	want := `export PATH="/opt/deploykit:$PATH"`
	if got != want {
		t.Fatalf("pathExportLine = %q，期望 %q", got, want)
	}
}

func TestRcFileForShellsAndDarwin(t *testing.T) {
	home := t.TempDir()
	if got := rcFileFor(home, "bash", "linux"); got != filepath.Join(home, ".bashrc") {
		t.Fatalf("Linux bash 应用 .bashrc: %s", got)
	}
	if got := rcFileFor(home, "zsh", "linux"); got != filepath.Join(home, ".zshrc") {
		t.Fatalf("zsh 应用 .zshrc: %s", got)
	}
	if got := rcFileFor(home, "fish", "linux"); got != filepath.Join(home, ".profile") {
		t.Fatalf("未知 shell 应用 .profile: %s", got)
	}
	// macOS 默认登录 bash 读 .bash_profile，不存在时新建它
	if got := rcFileFor(home, "bash", "darwin"); got != filepath.Join(home, ".bash_profile") {
		t.Fatalf("macOS bash 无配置时应选 .bash_profile: %s", got)
	}
	// 已有 .profile 时优先沿用，避免新建 .bash_profile 遮蔽原配置
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte(""), 0o644); err != nil {
		t.Fatalf("写入 .profile 失败: %v", err)
	}
	if got := rcFileFor(home, "bash", "darwin"); got != filepath.Join(home, ".profile") {
		t.Fatalf("macOS bash 应沿用已有 .profile: %s", got)
	}
}
