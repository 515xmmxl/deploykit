package sshx

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/515xmmxl/deploykit/internal/config"
)

// isolateAuthEnv 清空调试环境里可能存在的凭据、agent 与默认私钥。
func isolateAuthEnv(t *testing.T) string {
	t.Helper()
	t.Setenv("DEPLOYKIT_PASSWORD", "")
	t.Setenv("DEPLOYKIT_PASSWORD_TEST_1", "")
	t.Setenv("DEPLOYKIT_KEY_PASSPHRASE", "")
	t.Setenv("DEPLOYKIT_KEY_PASSPHRASE_TEST_1", "")
	t.Setenv("SSH_AUTH_SOCK", "/nonexistent/deploykit-agent.sock")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func TestAuthMethodsSkipsMissingKeyWhenPasswordAvailable(t *testing.T) {
	isolateAuthEnv(t)
	t.Setenv("DEPLOYKIT_PASSWORD", "secret")
	h := config.Host{Name: "test-1", Key: filepath.Join(t.TempDir(), "missing_key")}

	methods, cleanup, err := authMethods(h)
	if err != nil {
		t.Fatalf("已有密码时不应因私钥缺失失败: %v", err)
	}
	defer cleanup()
	if len(methods) == 0 {
		t.Fatal("应至少包含密码认证")
	}
}

func TestAuthMethodsSkipsInvalidKeyWhenPasswordAvailable(t *testing.T) {
	isolateAuthEnv(t)
	t.Setenv("DEPLOYKIT_PASSWORD", "secret")
	keyPath := filepath.Join(t.TempDir(), "bad_key")
	if err := os.WriteFile(keyPath, []byte("not a private key"), 0o600); err != nil {
		t.Fatalf("写入假私钥失败: %v", err)
	}
	h := config.Host{Name: "test-1", Key: keyPath}

	methods, cleanup, err := authMethods(h)
	if err != nil {
		t.Fatalf("已有密码时不应因私钥解析失败报错: %v", err)
	}
	defer cleanup()
	if len(methods) == 0 {
		t.Fatal("应至少包含密码认证")
	}
}

func TestAuthMethodsInvalidKeyWithoutOtherCredentialsFails(t *testing.T) {
	isolateAuthEnv(t)
	h := config.Host{Name: "test-1", Key: filepath.Join(t.TempDir(), "missing_key")}

	_, _, err := authMethods(h)
	if err == nil {
		t.Fatal("没有其他凭据时私钥缺失应报错")
	}
	if !strings.Contains(err.Error(), "读取私钥") {
		t.Fatalf("错误信息应说明私钥读取失败: %v", err)
	}
}

func TestAuthMethodsNoCredentialsFails(t *testing.T) {
	isolateAuthEnv(t)
	h := config.Host{Name: "test-1"}

	_, _, err := authMethods(h)
	if err == nil {
		t.Fatal("没有任何可用凭据时应报错")
	}
	if !strings.Contains(err.Error(), "没有可用凭据") {
		t.Fatalf("错误信息不符合预期: %v", err)
	}
}

// concurrencyProbe 记录 Write 被并发进入的最大数量。
type concurrencyProbe struct {
	active int32
	max    int32
	writes int32
}

func (p *concurrencyProbe) Write(b []byte) (int, error) {
	cur := atomic.AddInt32(&p.active, 1)
	for {
		old := atomic.LoadInt32(&p.max)
		if cur <= old || atomic.CompareAndSwapInt32(&p.max, old, cur) {
			break
		}
	}
	time.Sleep(time.Millisecond)
	atomic.AddInt32(&p.active, -1)
	atomic.AddInt32(&p.writes, 1)
	return len(b), nil
}

func TestSyncWriterSerializesConcurrentWrites(t *testing.T) {
	probe := &concurrencyProbe{}
	w := &syncWriter{w: probe}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if _, err := w.Write([]byte("x")); err != nil {
					t.Errorf("写入失败: %v", err)
				}
			}
		}()
	}
	wg.Wait()

	if got := atomic.LoadInt32(&probe.max); got != 1 {
		t.Fatalf("syncWriter 应串行写入，最大并发数为 %d", got)
	}
	if got := atomic.LoadInt32(&probe.writes); got != 40 {
		t.Fatalf("应完成 40 次写入，实际 %d", got)
	}
}

func TestEnvNameSuffix(t *testing.T) {
	cases := map[string]string{
		"test-1":  "TEST_1",
		"Prod.A":  "PROD_A",
		"my host": "MY_HOST",
	}
	for input, want := range cases {
		if got := envNameSuffix(input); got != want {
			t.Fatalf("envNameSuffix(%q) = %q，期望 %q", input, got, want)
		}
	}
	if PasswordEnvName("test-1") != "DEPLOYKIT_PASSWORD_TEST_1" {
		t.Fatalf("密码环境变量名不对: %s", PasswordEnvName("test-1"))
	}
	if KeyPassphraseEnvName("test-1") != "DEPLOYKIT_KEY_PASSPHRASE_TEST_1" {
		t.Fatalf("私钥口令环境变量名不对: %s", KeyPassphraseEnvName("test-1"))
	}
}
