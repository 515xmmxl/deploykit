package deploy

import (
	"bytes"
	"strings"
	"testing"

	"github.com/515xmmxl/deploykit/internal/config"
)

func TestShQuote(t *testing.T) {
	cases := map[string]string{
		"abc":         "'abc'",
		"/opt/a b":    "'/opt/a b'",
		"a'b":         `'a'\''b'`,
		"$(rm -rf /)": `'$(rm -rf /)'`,
	}
	for input, want := range cases {
		if got := shQuote(input); got != want {
			t.Fatalf("shQuote(%q) = %q，期望 %q", input, got, want)
		}
	}
}

func TestUpDryRunSkipUpload(t *testing.T) {
	cfg := &config.Config{
		Build:  config.Build{Artifact: "target/app.jar"},
		Remote: config.Remote{Dir: "/opt/app", Start: "sh start.sh"},
		Hosts:  []config.Host{{Name: "test-1", IP: "10.0.0.11", Port: 22, User: "root"}},
	}
	var out bytes.Buffer
	err := Up(Options{
		Config:       cfg,
		Hosts:        cfg.Hosts,
		Out:          &out,
		ArtifactPath: "/local/target/app.jar",
		DryRun:       true,
		SkipUpload:   true,
	})
	if err != nil {
		t.Fatalf("dry-run 失败: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "跳过上传") || !strings.Contains(text, "/opt/app/app.jar") {
		t.Fatalf("应提示跳过上传并给出远端包路径:\n%s", text)
	}
	if strings.Contains(text, "上传 /local") {
		t.Fatalf("跳过上传时不应打印上传动作:\n%s", text)
	}
}

func TestFormatBytes(t *testing.T) {
	cases := map[int64]string{
		0:           "0 B",
		1023:        "1023 B",
		1024:        "1.0 KB",
		1024 * 1024: "1.0 MB",
	}
	for input, want := range cases {
		if got := formatBytes(input); got != want {
			t.Fatalf("formatBytes(%d) = %q，期望 %q", input, got, want)
		}
	}
}
