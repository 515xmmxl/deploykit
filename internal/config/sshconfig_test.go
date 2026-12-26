package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTempFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写入测试文件失败: %v", err)
	}
	return path
}

func TestParseSSHConfigLookup(t *testing.T) {
	path := writeTempFile(t, t.TempDir(), "config", `
# 注释行
Host oa-test
    HostName 10.0.0.11
    User deploy
    Port 2202
    IdentityFile ~/.ssh/id_rsa

Host oa-test
    User ignored

Host *
    User default-user
    Port 22
`)
	blocks, err := parseSSHConfig(path, 0)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}

	alias, ok := lookupSSHAlias(blocks, "oa-test")
	if !ok {
		t.Fatal("应匹配到 oa-test")
	}
	// 先匹配先赢：同名 Host 的第二个块、Host * 都不能覆盖第一个块的值
	if alias.HostName != "10.0.0.11" || alias.User != "deploy" || alias.Port != 2202 {
		t.Fatalf("参数不符合预期: %+v", alias)
	}
	if alias.IdentityFile != "~/.ssh/id_rsa" {
		t.Fatalf("IdentityFile 不符合预期: %s", alias.IdentityFile)
	}

	// 只命中 Host * 时用兜底值
	fallback, ok := lookupSSHAlias(blocks, "other")
	if !ok || fallback.User != "default-user" || fallback.Port != 22 {
		t.Fatalf("Host * 兜底不符合预期: %+v", fallback)
	}
}

func TestParseSSHConfigIncludeAndNegate(t *testing.T) {
	dir := t.TempDir()
	extra := writeTempFile(t, dir, "extra.conf", "Host extra\n  HostName 10.0.0.12\n")
	path := writeTempFile(t, dir, "config", "Include "+filepath.ToSlash(extra)+"\n\nHost !bad *\n  User wildcard-user\n")

	blocks, err := parseSSHConfig(path, 0)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if alias, ok := lookupSSHAlias(blocks, "extra"); !ok || alias.HostName != "10.0.0.12" {
		t.Fatalf("Include 未生效: %+v ok=%v", alias, ok)
	}
	if _, ok := lookupSSHAlias(blocks, "bad"); ok {
		t.Fatal("否定模式应排除 bad")
	}
	if alias, ok := lookupSSHAlias(blocks, "good"); !ok || alias.User != "wildcard-user" {
		t.Fatalf("通配未生效: %+v ok=%v", alias, ok)
	}
}

func TestSplitSSHConfigLine(t *testing.T) {
	cases := []struct{ line, key, value string }{
		{"Host oa-test", "Host", "oa-test"},
		{"  Port 2202", "Port", "2202"},
		{"User=deploy", "User", "deploy"},
		{"HostName = 10.0.0.1", "HostName", "10.0.0.1"},
		{"Compression", "Compression", ""},
	}
	for _, c := range cases {
		key, value := splitSSHConfigLine(c.line)
		if key != c.key || value != c.value {
			t.Fatalf("%q 解析为 (%q,%q)，期望 (%q,%q)", c.line, key, value, c.key, c.value)
		}
	}
}

func TestExpandSSHPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	got := expandSSHPath("~/.ssh/config.d/*")
	want := filepath.Join(home, ".ssh", "config.d", "*")
	if got != want {
		t.Fatalf("展开结果 %q，期望 %q", got, want)
	}
	if expandSSHPath("/etc/ssh/config") != "/etc/ssh/config" {
		t.Fatal("绝对路径不应被改写")
	}
}

func TestResolveSSHIncludePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	// OpenSSH 规定用户配置里的相对 Include 路径相对于 ~/.ssh
	got := resolveSSHIncludePath("config.d/*")
	want := filepath.Join(home, ".ssh", "config.d", "*")
	if got != want {
		t.Fatalf("相对 Include 应基于 ~/.ssh，实际 %q，期望 %q", got, want)
	}
	if got := resolveSSHIncludePath(filepath.Join(home, "conf.d", "*.conf")); got != filepath.Join(home, "conf.d", "*.conf") {
		t.Fatalf("绝对 Include 路径不应被改写: %q", got)
	}
}

func TestParseSSHConfigRelativeInclude(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	sshDir := filepath.Join(home, ".ssh")
	configDir := filepath.Join(sshDir, "config.d")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("创建 .ssh/config.d 失败: %v", err)
	}
	writeTempFile(t, configDir, "extra.conf", "Host extra\n  HostName 10.0.0.12\n")
	configPath := writeTempFile(t, sshDir, "config", "Include config.d/*\n\nHost main\n  HostName 10.0.0.11\n")

	blocks, err := parseSSHConfig(configPath, 0)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if alias, ok := lookupSSHAlias(blocks, "extra"); !ok || alias.HostName != "10.0.0.12" {
		t.Fatalf("相对 Include 未生效: %+v ok=%v", alias, ok)
	}
	if alias, ok := lookupSSHAlias(blocks, "main"); !ok || alias.HostName != "10.0.0.11" {
		t.Fatalf("主配置未生效: %+v ok=%v", alias, ok)
	}
}
