package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const validYAML = `name: demo
build:
  command: ""
  artifact: target/demo.jar
remote:
  dir: /opt/demo
  start: sh start.sh
  healthCheck:
    interval: 5s
hosts:
  - name: test-1
    ip: 10.0.0.11
    tags: [test]
  - name: prod-1
    ip: 10.0.0.12
    tags: [prod]
`

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "deploy.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写入配置失败: %v", err)
	}
	return path
}

func TestLoadDefaults(t *testing.T) {
	path := writeConfig(t, validYAML)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Name != "demo" {
		t.Fatalf("name 不符合预期: %s", cfg.Name)
	}
	if cfg.Remote.KeepReleases != 3 {
		t.Fatalf("keepReleases 默认值不对: %d", cfg.Remote.KeepReleases)
	}
	if cfg.Remote.HealthCheck.Retries != 10 {
		t.Fatalf("retries 默认值不对: %d", cfg.Remote.HealthCheck.Retries)
	}
	if time.Duration(cfg.Remote.HealthCheck.Interval) != 5*time.Second {
		t.Fatalf("interval 解析不对: %v", cfg.Remote.HealthCheck.Interval)
	}
	// 未写 port/user 的主机补默认值，name 保留
	if cfg.Hosts[0].Port != 22 || cfg.Hosts[0].User != "root" {
		t.Fatalf("主机默认值不对: %+v", cfg.Hosts[0])
	}
	if cfg.RootDir != filepath.Dir(path) {
		t.Fatalf("RootDir 应为配置所在目录: %s", cfg.RootDir)
	}
}

func TestLoadValidation(t *testing.T) {
	cases := map[string]string{
		"缺产物":   strings.Replace(validYAML, "artifact: target/demo.jar", "artifact: \"\"", 1),
		"缺远端目录": strings.Replace(validYAML, "dir: /opt/demo", "dir: \"\"", 1),
		"缺启服命令": strings.Replace(validYAML, "start: sh start.sh", "start: \"\"", 1),
		"缺主机":   validYAML[:strings.Index(validYAML, "hosts:")],
	}
	for name, content := range cases {
		if _, err := Load(writeConfig(t, content)); err == nil {
			t.Fatalf("%s 应报错", name)
		}
	}
}

func TestSelectHosts(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}

	hosts, err := cfg.SelectHosts([]string{"test", "10.0.0.12"})
	if err != nil {
		t.Fatalf("选择失败: %v", err)
	}
	if len(hosts) != 2 {
		t.Fatalf("应按标签与 IP 取并集，实际 %d 台", len(hosts))
	}

	// 重复条件去重
	hosts, err = cfg.SelectHosts([]string{"test", "test-1"})
	if err != nil || len(hosts) != 1 {
		t.Fatalf("重复目标应去重: len=%d err=%v", len(hosts), err)
	}

	if _, err := cfg.SelectHosts(nil); err == nil {
		t.Fatal("空目标应报错")
	}
	if _, err := cfg.SelectHosts([]string{"missing"}); err == nil {
		t.Fatal("未匹配目标应报错")
	}
}

func TestLoadSSHHostAlias(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatalf("创建 .ssh 失败: %v", err)
	}
	sshConfig := "Host oa-test\n  HostName 10.0.0.11\n  User deploy\n  Port 2202\n  IdentityFile ~/.ssh/id_rsa\n"
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(sshConfig), 0o600); err != nil {
		t.Fatalf("写入 ssh config 失败: %v", err)
	}

	content := `build:
  artifact: target/demo.jar
remote:
  dir: /opt/demo
  start: sh start.sh
hosts:
  - name: oa
    sshHost: oa-test
  - name: pinned
    sshHost: oa-test
    ip: 10.0.0.99
    user: root
`
	cfg, err := Load(writeConfig(t, content))
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}

	oa := cfg.Hosts[0]
	if oa.IP != "10.0.0.11" || oa.User != "deploy" || oa.Port != 2202 {
		t.Fatalf("sshHost 别名未补全连接参数: %+v", oa)
	}
	if oa.Key != "~/.ssh/id_rsa" {
		t.Fatalf("sshHost 别名未补全私钥: %s", oa.Key)
	}

	// deploy.yaml 显式写的字段优先于 ssh config
	pinned := cfg.Hosts[1]
	if pinned.IP != "10.0.0.99" || pinned.User != "root" || pinned.Port != 2202 {
		t.Fatalf("显式字段应优先: %+v", pinned)
	}
}
