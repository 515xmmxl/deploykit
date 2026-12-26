package deploy

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/515xmmxl/deploykit/internal/config"
	"github.com/515xmmxl/deploykit/internal/sshx"
)

// remoteClient 抽象远端操作，单测可替换为假实现，避免依赖真实 SSH 主机。
type remoteClient interface {
	Run(cmd string, out io.Writer) error
	RunOutput(cmd string) (string, error)
	Upload(localPath, remotePath string, onProgress func(written, total int64)) (int64, error)
	Close()
}

// dialHost 默认连接真实 SSH；单测中可替换为假实现。
var dialHost = func(h config.Host) (remoteClient, error) {
	return sshx.Dial(h)
}

// Options 部署/回滚/查询的公共参数。
type Options struct {
	Config       *config.Config
	Hosts        []config.Host
	Out          io.Writer
	ArtifactPath string // 本地产物绝对路径（up 使用）
	DryRun       bool
	AutoRollback bool // start 或健康检查失败时自动恢复本次备份
	SkipUpload   bool // 不传产物、不备份，直接用远端现有包执行启停与健康检查
}

// Build 在项目根目录执行构建命令，返回产物绝对路径。
func Build(cfg *config.Config, out io.Writer) (string, error) {
	artifact := cfg.Build.Artifact
	if !filepath.IsAbs(artifact) {
		artifact = filepath.Join(cfg.RootDir, artifact)
	}
	if cfg.Build.Command != "" {
		fmt.Fprintf(out, "==> 本地构建: %s\n", cfg.Build.Command)
		if err := runLocal(cfg.Build.Command, cfg.RootDir, out); err != nil {
			return "", fmt.Errorf("本地构建失败: %w", err)
		}
	}
	if _, err := os.Stat(artifact); err != nil {
		return "", fmt.Errorf("构建产物不存在: %s", artifact)
	}
	return artifact, nil
}

// Deploy 先按需构建，再执行 Up；dry-run 既不构建也不连接主机。
// CLI 的 up 与 MCP 的 deploy_run 共用这条入口，避免构建前处理重复。
func Deploy(opts Options, skipBuild bool) error {
	artifact := opts.Config.Build.Artifact
	if !filepath.IsAbs(artifact) {
		artifact = filepath.Join(opts.Config.RootDir, artifact)
	}
	// 不传包时构建没有意义，也不检查产物是否存在（用的是远端现有包）
	if !opts.DryRun && !opts.SkipUpload {
		if skipBuild {
			if _, err := os.Stat(artifact); err != nil {
				return fmt.Errorf("指定了 --skip-build，但构建产物不存在: %s", artifact)
			}
		} else {
			var err error
			if artifact, err = Build(opts.Config, opts.Out); err != nil {
				return err
			}
		}
	}
	opts.ArtifactPath = artifact
	return Up(opts)
}

// Up 执行完整部署：上传到临时目录 -> 备份旧包 -> 原子替换 -> 停服 -> 启服 -> 健康检查。
func Up(opts Options) error {
	cfg := opts.Config
	base := filepath.Base(opts.ArtifactPath)
	ts := time.Now().Format("20060102-150405")
	dir := strings.TrimRight(cfg.Remote.Dir, "/")

	if opts.DryRun {
		for _, h := range opts.Hosts {
			fmt.Fprintf(opts.Out, "[%s] 目标 %s@%s:%d 目录 %s\n", h.Name, h.User, h.IP, h.Port, dir)
			if opts.SkipUpload {
				fmt.Fprintf(opts.Out, "[%s] 跳过上传，直接使用远端现有包 %s/%s\n", h.Name, dir, base)
			} else {
				fmt.Fprintf(opts.Out, "[%s] 上传 %s -> %s/%s（备份到 %s/.deploykit/backups/%s）\n", h.Name, opts.ArtifactPath, dir, base, dir, ts)
			}
			if cfg.Remote.Stop != "" {
				fmt.Fprintf(opts.Out, "[%s] 停服: %s\n", h.Name, cfg.Remote.Stop)
			}
			fmt.Fprintf(opts.Out, "[%s] 启服: %s\n", h.Name, cfg.Remote.Start)
			if cfg.Remote.HealthCheck.Command != "" {
				fmt.Fprintf(opts.Out, "[%s] 健康检查: %s（重试 %d 次，间隔 %s）\n", h.Name,
					cfg.Remote.HealthCheck.Command, cfg.Remote.HealthCheck.Retries, time.Duration(cfg.Remote.HealthCheck.Interval))
			}
		}
		return nil
	}

	return runOnHosts(opts, func(h config.Host, logf func(string, ...any)) error {
		return deployOneHost(opts, h, base, ts, logf)
	})
}

// Hosts 并发测试各主机 SSH 连通性，部署前确认网络、凭据与 known_hosts 配置可用。
func Hosts(opts Options) error {
	return runOnHosts(opts, func(h config.Host, logf func(string, ...any)) error {
		start := time.Now()
		client, err := dialHost(h)
		if err != nil {
			return err
		}
		client.Close()
		tags := ""
		if len(h.Tags) > 0 {
			tags = fmt.Sprintf(" tags=%s", strings.Join(h.Tags, ","))
		}
		logf("%s@%s:%d 连接成功 (%s)%s", h.User, h.IP, h.Port, time.Since(start).Round(time.Millisecond), tags)
		return nil
	})
}

// Rollback 恢复最近一次备份并重启服务。
func Rollback(opts Options) error {
	cfg := opts.Config
	base := filepath.Base(cfg.Build.Artifact)
	return runOnHosts(opts, func(h config.Host, logf func(string, ...any)) error {
		client, err := dialHost(h)
		if err != nil {
			return err
		}
		defer client.Close()

		dir := strings.TrimRight(cfg.Remote.Dir, "/")
		backups := dir + "/.deploykit/backups"
		// 只选包含实际产物的备份，避免历史遗留的空目录被当成最新备份
		out, _ := client.RunOutput(latestBackupCommand(backups, base))
		latest := strings.TrimSpace(out)
		if latest == "" {
			return fmt.Errorf("没有可回滚的备份")
		}
		backupDir := path.Dir(latest)
		if err := restoreAndRestart(client, dir, backupDir, base, cfg, logf); err != nil {
			return err
		}
		// 消费掉本次备份，连续回滚可继续回退到更早版本
		if out, err := client.RunOutput(fmt.Sprintf("rm -rf %s", shQuote(backupDir))); err != nil {
			logf("清理已回滚备份失败（已忽略）: %v %s", err, strings.TrimSpace(out))
		}
		logf("回滚完成")
		return nil
	})
}

// latestBackupCommand 按修改时间找最新的、确实包含产物的备份文件。
func latestBackupCommand(backups, base string) string {
	return fmt.Sprintf("ls -1t %s/*/%s 2>/dev/null | head -n 1", shQuote(backups), shQuote(base))
}

// Status 查看各主机上的产物信息、进程与最近备份。
func Status(opts Options) error {
	cfg := opts.Config
	base := filepath.Base(cfg.Build.Artifact)
	return runOnHosts(opts, func(h config.Host, logf func(string, ...any)) error {
		client, err := dialHost(h)
		if err != nil {
			return err
		}
		defer client.Close()

		dir := strings.TrimRight(cfg.Remote.Dir, "/")
		out, _ := client.RunOutput(statusCommand(dir, base))
		for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
			if strings.TrimSpace(line) != "" {
				logf("%s", line)
			}
		}
		return nil
	})
}

// statusCommand 组装只读查询命令；过滤掉承载该命令的远端 shell 自身。
func statusCommand(dir, base string) string {
	pattern := shQuote(regexp.QuoteMeta(base))
	return fmt.Sprintf("ls -l %s 2>/dev/null; echo '--- 进程 ---'; pgrep -af %s | awk -v pid=$$ '$1 != pid' | head -n 3; echo '--- 最近备份 ---'; ls -1t %s 2>/dev/null | head -n 3",
		shQuote(dir+"/"+base), pattern, shQuote(dir+"/.deploykit/backups"))
}

func deployOneHost(opts Options, h config.Host, base, ts string, logf func(string, ...any)) error {
	cfg := opts.Config
	logf("连接 %s@%s:%d", h.User, h.IP, h.Port)
	client, err := dialHost(h)
	if err != nil {
		return err
	}
	defer client.Close()

	dir := strings.TrimRight(cfg.Remote.Dir, "/")
	tmpDir := dir + "/.deploykit/tmp/" + ts
	backupDir := dir + "/.deploykit/backups/" + ts
	backedUp := false
	replaced := false

	// 跳过上传：不建临时目录、不备份，直接用远端现有包重启，适合只改配置或脚本的场景
	if opts.SkipUpload {
		logf("跳过上传，直接使用远端现有包 %s", dir+"/"+base)
	} else {
		if out, err := client.RunOutput(fmt.Sprintf("mkdir -p %s", shQuote(tmpDir))); err != nil {
			return fmt.Errorf("创建远端目录失败: %w (%s)", err, strings.TrimSpace(out))
		}
		// 无论成功失败都清掉本次临时目录，避免残留占用远端磁盘
		defer client.RunOutput(fmt.Sprintf("rm -rf %s", shQuote(tmpDir)))
		// 替换线上包前失败时删掉本次备份目录，避免残留空目录污染 rollback
		defer func() {
			if backedUp && !replaced {
				client.RunOutput(fmt.Sprintf("rm -rf %s", shQuote(backupDir)))
			}
		}()

		// 旧产物存在才创建备份目录并复制，没有旧版本时不留下空目录
		if _, err := client.RunOutput(fmt.Sprintf("test -f %s", shQuote(dir+"/"+base))); err == nil {
			backupCmd := fmt.Sprintf("mkdir -p %s && cp -a %s %s",
				shQuote(backupDir), shQuote(dir+"/"+base), shQuote(backupDir+"/"+base))
			if out, err := client.RunOutput(backupCmd); err != nil {
				client.RunOutput(fmt.Sprintf("rm -rf %s", shQuote(backupDir)))
				return fmt.Errorf("备份旧版本失败: %w (%s)", err, strings.TrimSpace(out))
			}
			backedUp = true
			logf("已备份旧版本 -> %s", backupDir)
		}

		// 先传到临时目录，停服后再 mv 替换，避免上传中断或覆盖运行中的产物
		logf("上传 %s -> %s", opts.ArtifactPath, dir+"/"+base)
		if _, err := client.Upload(opts.ArtifactPath, tmpDir+"/"+base, func(written, total int64) {
			logf("上传进度 %d%% (%s/%s)", written*100/total, formatBytes(written), formatBytes(total))
		}); err != nil {
			return fmt.Errorf("上传失败: %w", err)
		}

		if err := runRemote(client, dir, cfg.Remote.Stop, logf, true); err != nil {
			return err
		}
		if out, err := client.RunOutput(fmt.Sprintf("mv -f %s %s", shQuote(tmpDir+"/"+base), shQuote(dir+"/"+base))); err != nil {
			return fmt.Errorf("替换产物失败: %w (%s)", err, strings.TrimSpace(out))
		}
		replaced = true
		logf("已上传并替换 %s", dir+"/"+base)
	}

	// start 或健康检查失败时按需用本次备份自动回滚，避免服务停留在坏版本
	fail := func(cause error) error {
		if !opts.AutoRollback {
			return cause
		}
		if !backedUp {
			return fmt.Errorf("%w（无旧版本备份，无法自动回滚）", cause)
		}
		logf("部署失败，开始自动回滚: %v", cause)
		if rbErr := restoreAndRestart(client, dir, backupDir, base, cfg, logf); rbErr != nil {
			return fmt.Errorf("%w；自动回滚失败: %v", cause, rbErr)
		}
		return fmt.Errorf("%w（已自动回滚到旧版本）", cause)
	}

	if opts.SkipUpload {
		if err := runRemote(client, dir, cfg.Remote.Stop, logf, true); err != nil {
			return fail(err)
		}
	}
	if err := runRemote(client, dir, cfg.Remote.Start, logf, false); err != nil {
		return fail(err)
	}
	if err := healthCheck(client, cfg.Remote.HealthCheck, logf); err != nil {
		return fail(err)
	}
	pruneBackups(client, dir, cfg.Remote.KeepReleases, logf)
	logf("部署完成")
	return nil
}

// restoreAndRestart 用指定备份目录里的产物原子恢复线上包，再停服/启服/健康检查；
// rollback 与 up --auto-rollback 共用这条恢复路径。
func restoreAndRestart(client remoteClient, dir, backupDir, base string, cfg *config.Config, logf func(string, ...any)) error {
	// 先把备份复制到临时目录，再停服并原子 mv 替换，避免中断留下半截产物
	tmpDir := fmt.Sprintf("%s/.deploykit/tmp/restore-%d", dir, time.Now().UnixNano())
	stageCmd := fmt.Sprintf("mkdir -p %s && cp -a %s %s",
		shQuote(tmpDir), shQuote(backupDir+"/"+base), shQuote(tmpDir+"/"+base))
	if out, err := client.RunOutput(stageCmd); err != nil {
		client.RunOutput(fmt.Sprintf("rm -rf %s", shQuote(tmpDir)))
		return fmt.Errorf("恢复备份失败: %w (%s)", err, strings.TrimSpace(out))
	}
	if err := runRemote(client, dir, cfg.Remote.Stop, logf, true); err != nil {
		client.RunOutput(fmt.Sprintf("rm -rf %s", shQuote(tmpDir)))
		return err
	}
	if out, err := client.RunOutput(fmt.Sprintf("mv -f %s %s", shQuote(tmpDir+"/"+base), shQuote(dir+"/"+base))); err != nil {
		client.RunOutput(fmt.Sprintf("rm -rf %s", shQuote(tmpDir)))
		return fmt.Errorf("替换产物失败: %w (%s)", err, strings.TrimSpace(out))
	}
	client.RunOutput(fmt.Sprintf("rm -rf %s", shQuote(tmpDir)))
	logf("已恢复备份 %s", path.Base(backupDir))
	if err := runRemote(client, dir, cfg.Remote.Start, logf, false); err != nil {
		return err
	}
	return healthCheck(client, cfg.Remote.HealthCheck, logf)
}

// runOnHosts 并发在多台主机上执行 fn，汇总失败主机。
func runOnHosts(opts Options, fn func(h config.Host, logf func(string, ...any)) error) error {
	var mu sync.Mutex
	var wg sync.WaitGroup
	errs := make([]error, len(opts.Hosts))
	for i, h := range opts.Hosts {
		wg.Add(1)
		go func(i int, h config.Host) {
			defer wg.Done()
			logf := func(format string, a ...any) {
				mu.Lock()
				defer mu.Unlock()
				fmt.Fprintf(opts.Out, "[%s] %s\n", h.Name, fmt.Sprintf(format, a...))
			}
			errs[i] = fn(h, logf)
		}(i, h)
	}
	wg.Wait()

	var failed []string
	for i, err := range errs {
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", opts.Hosts[i].Name, err))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("以下主机失败:\n  %s", strings.Join(failed, "\n  "))
	}
	return nil
}

func runRemote(client remoteClient, dir, cmd string, logf func(string, ...any), tolerateFail bool) error {
	if cmd == "" {
		return nil
	}
	logf("执行: %s", cmd)
	w := &logWriter{logf: logf}
	err := client.Run(fmt.Sprintf("cd %s && %s", shQuote(dir), cmd), w)
	w.Flush()
	if err != nil {
		if tolerateFail {
			// 停服脚本在进程未运行时返回非零是常见情况，不阻断部署
			logf("命令返回非零（已忽略）: %v", err)
			return nil
		}
		return fmt.Errorf("远端命令失败: %s: %w", cmd, err)
	}
	return nil
}

func healthCheck(client remoteClient, hc config.HealthCheck, logf func(string, ...any)) error {
	if hc.Command == "" {
		return nil
	}
	retries := hc.Retries
	if retries <= 0 {
		retries = 1
	}
	interval := time.Duration(hc.Interval)
	if interval <= 0 {
		interval = time.Second
	}
	var lastOut string
	for i := 1; i <= retries; i++ {
		out, err := client.RunOutput(hc.Command)
		if err == nil {
			logf("健康检查通过（第 %d 次）", i)
			return nil
		}
		lastOut = strings.TrimSpace(out)
		logf("健康检查未通过（第 %d/%d 次）: %v %s", i, retries, err, lastOut)
		if i < retries {
			time.Sleep(interval)
		}
	}
	return fmt.Errorf("健康检查失败: %s", lastOut)
}

func pruneBackups(client remoteClient, dir string, keep int, logf func(string, ...any)) {
	if keep <= 0 {
		return
	}
	backups := dir + "/.deploykit/backups"
	// 按修改时间倒序保留最新 keep 份，其余删除
	cmd := fmt.Sprintf("ls -1t %s 2>/dev/null | tail -n +%d | while read d; do rm -rf %s/$d; done",
		shQuote(backups), keep+1, shQuote(backups))
	if _, err := client.RunOutput(cmd); err != nil {
		logf("清理旧备份失败（已忽略）: %v", err)
	}
}

func runLocal(command, dir string, out io.Writer) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", command)
	} else {
		cmd = exec.Command("sh", "-c", command)
	}
	cmd.Dir = dir
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

// shQuote 用单引号包裹远端路径或参数，避免空格和特殊字符被 shell 解释。
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// formatBytes 把字节数格式化为易读单位，用于上传进度输出。
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// logWriter 把远端命令输出按行切分后交给带前缀的日志函数。
type logWriter struct {
	logf func(string, ...any)
	buf  []byte
}

func (w *logWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:i]), "\r")
		if line != "" {
			w.logf("%s", line)
		}
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

// Flush 输出末尾没有换行的残留内容，命令结束时调用，避免丢失最后一行日志。
func (w *logWriter) Flush() {
	if len(w.buf) == 0 {
		return
	}
	line := strings.TrimRight(string(w.buf), "\r")
	w.buf = nil
	if line != "" {
		w.logf("%s", line)
	}
}
