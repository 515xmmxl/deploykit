package deploy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/515xmmxl/deploykit/internal/config"
)

// fakeRemote 记录所有远端命令，便于验证流程顺序与清理行为。
type fakeRemote struct {
	mu        sync.Mutex
	commands  []string
	runOutput func(cmd string) (string, error)
	run       func(cmd string, out io.Writer) error
	upload    func(local, remote string, onProgress func(written, total int64)) (int64, error)
	closed    bool
}

func (f *fakeRemote) record(cmd string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, cmd)
}

func (f *fakeRemote) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.commands))
	copy(out, f.commands)
	return out
}

func (f *fakeRemote) indexOf(substr string) int {
	for i, cmd := range f.snapshot() {
		if strings.Contains(cmd, substr) {
			return i
		}
	}
	return -1
}

func (f *fakeRemote) hasCommandContaining(substr string) bool {
	return f.indexOf(substr) >= 0
}

func (f *fakeRemote) Run(cmd string, out io.Writer) error {
	f.record(cmd)
	if f.run != nil {
		return f.run(cmd, out)
	}
	return nil
}

func (f *fakeRemote) RunOutput(cmd string) (string, error) {
	f.record(cmd)
	if f.runOutput != nil {
		return f.runOutput(cmd)
	}
	return "", nil
}

func (f *fakeRemote) Upload(localPath, remotePath string, onProgress func(written, total int64)) (int64, error) {
	f.record("UPLOAD " + remotePath)
	if f.upload != nil {
		return f.upload(localPath, remotePath, onProgress)
	}
	return 1, nil
}

func (f *fakeRemote) Close() {
	f.closed = true
}

func withFakeHost(t *testing.T, fake *fakeRemote) {
	t.Helper()
	old := dialHost
	dialHost = func(h config.Host) (remoteClient, error) {
		return fake, nil
	}
	t.Cleanup(func() {
		dialHost = old
	})
}

func testDeployConfig() *config.Config {
	return &config.Config{
		Build:  config.Build{Artifact: "target/app.jar"},
		Remote: config.Remote{Dir: "/opt/app", Stop: "sh stop.sh", Start: "sh start.sh"},
		Hosts:  []config.Host{{Name: "test-1", IP: "10.0.0.11", Port: 22, User: "root"}},
	}
}

func noopLog(string, ...any) {}

func TestDeployOneHostFirstDeployCreatesNoBackupDir(t *testing.T) {
	fake := &fakeRemote{
		runOutput: func(cmd string) (string, error) {
			if strings.HasPrefix(cmd, "test -f") {
				return "", errors.New("exit status 1")
			}
			return "", nil
		},
	}
	withFakeHost(t, fake)
	cfg := testDeployConfig()
	opts := Options{Config: cfg, Hosts: cfg.Hosts, ArtifactPath: "/local/target/app.jar", Out: &bytes.Buffer{}}

	if err := deployOneHost(opts, cfg.Hosts[0], "app.jar", "20260101-000000", noopLog); err != nil {
		t.Fatalf("首次部署失败: %v", err)
	}
	if fake.hasCommandContaining("/.deploykit/backups/20260101-000000") {
		t.Fatalf("没有旧产物时不应创建备份目录:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
	stopIdx := fake.indexOf("sh stop.sh")
	mvIdx := fake.indexOf("mv -f")
	if stopIdx < 0 || mvIdx < 0 || stopIdx > mvIdx {
		t.Fatalf("应先停服再替换产物，命令:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
}

func TestDeployOneHostBacksUpOldAndOrdersUploadStopReplace(t *testing.T) {
	fake := &fakeRemote{}
	withFakeHost(t, fake)
	cfg := testDeployConfig()
	opts := Options{Config: cfg, Hosts: cfg.Hosts, ArtifactPath: "/local/target/app.jar", Out: &bytes.Buffer{}}

	if err := deployOneHost(opts, cfg.Hosts[0], "app.jar", "20260101-000000", noopLog); err != nil {
		t.Fatalf("部署失败: %v", err)
	}
	backupCmd := "mkdir -p '/opt/app/.deploykit/backups/20260101-000000' && cp -a '/opt/app/app.jar' '/opt/app/.deploykit/backups/20260101-000000/app.jar'"
	if !fake.hasCommandContaining(backupCmd) {
		t.Fatalf("应备份旧版本，命令:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
	uploadIdx := fake.indexOf("UPLOAD /opt/app/.deploykit/tmp/20260101-000000/app.jar")
	stopIdx := fake.indexOf("sh stop.sh")
	mvIdx := fake.indexOf("mv -f")
	startIdx := fake.indexOf("sh start.sh")
	if uploadIdx < 0 || stopIdx < 0 || mvIdx < 0 || startIdx < 0 {
		t.Fatalf("缺少部署步骤:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
	if !(uploadIdx < stopIdx && stopIdx < mvIdx && mvIdx < startIdx) {
		t.Fatalf("步骤顺序应为 上传 -> 停服 -> 替换 -> 启服，实际:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
}

func TestDeployOneHostUploadFailureCleansBackupDir(t *testing.T) {
	fake := &fakeRemote{
		upload: func(local, remote string, onProgress func(written, total int64)) (int64, error) {
			return 0, errors.New("网络中断")
		},
	}
	withFakeHost(t, fake)
	cfg := testDeployConfig()
	opts := Options{Config: cfg, Hosts: cfg.Hosts, ArtifactPath: "/local/target/app.jar", Out: &bytes.Buffer{}}

	err := deployOneHost(opts, cfg.Hosts[0], "app.jar", "20260101-000000", noopLog)
	if err == nil || !strings.Contains(err.Error(), "上传失败") {
		t.Fatalf("上传失败应返回错误: %v", err)
	}
	if !fake.hasCommandContaining("rm -rf '/opt/app/.deploykit/backups/20260101-000000'") {
		t.Fatalf("上传失败后应清掉本次备份目录:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
	if fake.hasCommandContaining("sh stop.sh") || fake.hasCommandContaining("sh start.sh") {
		t.Fatalf("上传失败不应停服或启服:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
}

func TestDeployOneHostReplaceFailureCleansBackupDir(t *testing.T) {
	fake := &fakeRemote{
		runOutput: func(cmd string) (string, error) {
			if strings.HasPrefix(cmd, "mv -f") {
				return "", errors.New("exit status 1")
			}
			return "", nil
		},
	}
	withFakeHost(t, fake)
	cfg := testDeployConfig()
	opts := Options{Config: cfg, Hosts: cfg.Hosts, ArtifactPath: "/local/target/app.jar", Out: &bytes.Buffer{}}

	err := deployOneHost(opts, cfg.Hosts[0], "app.jar", "20260101-000000", noopLog)
	if err == nil || !strings.Contains(err.Error(), "替换产物失败") {
		t.Fatalf("替换失败应返回错误: %v", err)
	}
	if !fake.hasCommandContaining("rm -rf '/opt/app/.deploykit/backups/20260101-000000'") {
		t.Fatalf("替换失败后旧包未被改动，应清掉本次备份目录:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
	if fake.hasCommandContaining("sh start.sh") {
		t.Fatalf("替换失败不应启服:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
}

func TestDeployOneHostSkipUploadStopsBeforeStart(t *testing.T) {
	fake := &fakeRemote{}
	withFakeHost(t, fake)
	cfg := testDeployConfig()
	opts := Options{Config: cfg, Hosts: cfg.Hosts, SkipUpload: true, Out: &bytes.Buffer{}}

	if err := deployOneHost(opts, cfg.Hosts[0], "app.jar", "20260101-000000", noopLog); err != nil {
		t.Fatalf("部署失败: %v", err)
	}
	stopIdx := fake.indexOf("sh stop.sh")
	startIdx := fake.indexOf("sh start.sh")
	if stopIdx < 0 || startIdx < 0 || stopIdx > startIdx {
		t.Fatalf("应停服后启服，命令:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
	if fake.hasCommandContaining("UPLOAD ") || fake.hasCommandContaining("/.deploykit/backups/") {
		t.Fatalf("跳过上传时不应上传或备份:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
}

func TestRollbackNoBackup(t *testing.T) {
	fake := &fakeRemote{}
	withFakeHost(t, fake)
	cfg := testDeployConfig()
	opts := Options{Config: cfg, Hosts: cfg.Hosts, Out: &bytes.Buffer{}}

	err := Rollback(opts)
	if err == nil || !strings.Contains(err.Error(), "没有可回滚的备份") {
		t.Fatalf("无备份时应报错: %v", err)
	}
	if fake.hasCommandContaining("sh stop.sh") {
		t.Fatalf("无备份时不应执行停服:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
}

func TestRollbackRestoresAtomicallyAfterStop(t *testing.T) {
	backupFile := "/opt/app/.deploykit/backups/20260101-000001/app.jar"
	fake := &fakeRemote{
		runOutput: func(cmd string) (string, error) {
			if strings.HasPrefix(cmd, "ls -1t") {
				return backupFile + "\n", nil
			}
			return "", nil
		},
	}
	withFakeHost(t, fake)
	cfg := testDeployConfig()
	opts := Options{Config: cfg, Hosts: cfg.Hosts, Out: &bytes.Buffer{}}

	if err := Rollback(opts); err != nil {
		t.Fatalf("回滚失败: %v", err)
	}
	stageIdx := fake.indexOf("cp -a '/opt/app/.deploykit/backups/20260101-000001/app.jar' '/opt/app/.deploykit/tmp/restore-")
	stopIdx := fake.indexOf("sh stop.sh")
	mvIdx := fake.indexOf("mv -f '/opt/app/.deploykit/tmp/restore-")
	startIdx := fake.indexOf("sh start.sh")
	if stageIdx < 0 || stopIdx < 0 || mvIdx < 0 || startIdx < 0 {
		t.Fatalf("回滚步骤不完整:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
	if !(stageIdx < stopIdx && stopIdx < mvIdx && mvIdx < startIdx) {
		t.Fatalf("回滚应先暂存 -> 停服 -> 原子替换 -> 启服，实际:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
	if fake.hasCommandContaining("cp -a '/opt/app/.deploykit/backups/20260101-000001/app.jar' '/opt/app/app.jar'") {
		t.Fatal("不应直接覆盖线上产物")
	}
	if !fake.hasCommandContaining("rm -rf '/opt/app/.deploykit/backups/20260101-000001'") {
		t.Fatalf("回滚成功后应删除已消费的备份:\n%s", strings.Join(fake.snapshot(), "\n"))
	}
	if !fake.closed {
		t.Fatal("回滚完成后应关闭连接")
	}
}

func TestLatestBackupCommandQuotesPaths(t *testing.T) {
	got := latestBackupCommand("/opt/a b/.deploykit/backups", "app.jar")
	want := "ls -1t '/opt/a b/.deploykit/backups'/*/'app.jar' 2>/dev/null | head -n 1"
	if got != want {
		t.Fatalf("latestBackupCommand = %q，期望 %q", got, want)
	}
}

func TestStatusCommandFiltersShellAndQuotesPattern(t *testing.T) {
	cmd := statusCommand("/opt/app", "app.jar")
	checks := []string{
		"ls -l '/opt/app/app.jar'",
		"pgrep -af 'app\\.jar'",
		"awk -v pid=$$ '$1 != pid'",
		"ls -1t '/opt/app/.deploykit/backups'",
	}
	for _, want := range checks {
		if !strings.Contains(cmd, want) {
			t.Fatalf("statusCommand 缺少 %q:\n%s", want, cmd)
		}
	}
}

func TestLogWriterFlushTrailingLine(t *testing.T) {
	var lines []string
	w := &logWriter{logf: func(format string, a ...any) {
		lines = append(lines, fmt.Sprintf(format, a...))
	}}
	if _, err := w.Write([]byte("line1\r\nline2\n")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if len(lines) != 2 || lines[0] != "line1" || lines[1] != "line2" {
		t.Fatalf("按行输出不符合预期: %v", lines)
	}
	if _, err := w.Write([]byte("tail-no-newline")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("Flush 前不应输出未换行内容: %v", lines)
	}
	w.Flush()
	if len(lines) != 3 || lines[2] != "tail-no-newline" {
		t.Fatalf("Flush 应输出末尾残留内容: %v", lines)
	}
	w.Flush()
	if len(lines) != 3 {
		t.Fatalf("重复 Flush 不应重复输出: %v", lines)
	}
}

func TestRunRemoteFlushesTrailingOutput(t *testing.T) {
	fake := &fakeRemote{
		run: func(cmd string, out io.Writer) error {
			_, err := out.Write([]byte("trailing"))
			return err
		},
	}
	var lines []string
	logf := func(format string, a ...any) {
		lines = append(lines, fmt.Sprintf(format, a...))
	}
	if err := runRemote(fake, "/opt/app", "sh test.sh", logf, false); err != nil {
		t.Fatalf("runRemote 失败: %v", err)
	}
	if len(lines) == 0 || lines[len(lines)-1] != "trailing" {
		t.Fatalf("尾部输出未通过 Flush 写出: %v", lines)
	}
}
