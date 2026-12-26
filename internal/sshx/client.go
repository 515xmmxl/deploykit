package sshx

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/515xmmxl/deploykit/internal/config"
)

// Client 封装一次 SSH 连接及其 SFTP 会话。
type Client struct {
	ssh  *ssh.Client
	sftp *sftp.Client
}

// Dial 使用环境变量密码、ssh-agent 或私钥连接目标主机。
func Dial(h config.Host) (*Client, error) {
	auths, cleanup, err := authMethods(h)
	if err != nil {
		return nil, err
	}
	// 认证结束后即可关闭 ssh-agent 连接，后续命令不再需要它
	defer cleanup()
	cfg := &ssh.ClientConfig{
		User:            h.User,
		Auth:            auths,
		HostKeyCallback: hostKeyCallback(),
		Timeout:         10 * time.Second,
	}
	addr := net.JoinHostPort(h.IP, fmt.Sprint(h.Port))
	conn, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		return nil, fmt.Errorf("SSH 连接 %s 失败: %w", addr, err)
	}
	sc, err := sftp.NewClient(conn)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("启动 SFTP 失败: %w", err)
	}
	return &Client{ssh: conn, sftp: sc}, nil
}

func (c *Client) Close() {
	if c.sftp != nil {
		c.sftp.Close()
	}
	if c.ssh != nil {
		c.ssh.Close()
	}
}

// Run 在远端执行命令，stdout/stderr 合并流式写入 out。
// x/crypto/ssh 会用两个 goroutine 并发拷贝 stdout/stderr，这里加锁保证 out 并发安全。
func (c *Client) Run(cmd string, out io.Writer) error {
	session, err := c.ssh.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	if out != nil {
		w := &syncWriter{w: out}
		session.Stdout = w
		session.Stderr = w
	}
	return session.Run(cmd)
}

// syncWriter 让并发写串行落到同一个 writer，避免日志/输出数据竞争。
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// RunOutput 执行命令并返回合并输出，适合检查类命令。
func (c *Client) RunOutput(cmd string) (string, error) {
	var sb strings.Builder
	err := c.Run(cmd, &sb)
	return sb.String(), err
}

// Upload 通过 SFTP 把本地文件传到远端路径；onProgress 可为 nil，按已写字节数回调。
func (c *Client) Upload(localPath, remotePath string, onProgress func(written, total int64)) (int64, error) {
	src, err := os.Open(localPath)
	if err != nil {
		return 0, err
	}
	defer src.Close()
	var total int64
	if info, err := src.Stat(); err == nil {
		total = info.Size()
	}
	dst, err := c.sftp.Create(remotePath)
	if err != nil {
		return 0, err
	}
	w := &progressWriter{w: dst, total: total, onProgress: onProgress}
	written, copyErr := io.Copy(w, src)
	// SFTP 关闭阶段的错误可能只在 Close 时返回，不能吞掉，否则坏文件会被当成上传成功
	if closeErr := dst.Close(); copyErr == nil && closeErr != nil {
		return written, fmt.Errorf("关闭远端文件失败: %w", closeErr)
	}
	return written, copyErr
}

// progressWriter 统计已写字节，每跨过 10% 回调一次，避免高频日志输出。
type progressWriter struct {
	w          io.Writer
	total      int64
	written    int64
	lastPct    int
	onProgress func(written, total int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.written += int64(n)
	if p.onProgress != nil && p.total > 0 {
		pct := int(p.written * 100 / p.total)
		if pct/10 != p.lastPct/10 || p.written == p.total {
			p.lastPct = pct
			p.onProgress(p.written, p.total)
		}
	}
	return n, err
}

// authMethods 组装认证方式：环境变量密码优先，其次 ssh-agent，最后私钥（配置指定或默认私钥）。
// cleanup 用于关闭 ssh-agent 连接，调用方在认证结束后执行。
func authMethods(h config.Host) (methods []ssh.AuthMethod, cleanup func(), err error) {
	cleanup = func() {}
	// 出错时（如已连上 ssh-agent 后私钥失败）也要关闭 agent 连接，避免句柄泄漏
	defer func() {
		if err != nil {
			cleanup()
		}
	}()
	if pwd := password(h); pwd != "" {
		methods = append(methods, ssh.Password(pwd))
	}
	if am, closeAgent := agentAuth(); am != nil {
		methods = append(methods, am)
		cleanup = closeAgent
	}

	keys := []string{h.Key}
	if h.Key == "" {
		keys = []string{"~/.ssh/id_ed25519", "~/.ssh/id_rsa"}
	}
	for _, keyPath := range keys {
		p, err := expandHome(keyPath)
		if err != nil {
			if h.Key != "" && len(methods) == 0 {
				return nil, cleanup, err
			}
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			// 已有密码/agent 可用时跳过无效私钥，避免模板默认 key 阻断登录
			if h.Key != "" && len(methods) == 0 {
				return nil, cleanup, fmt.Errorf("读取私钥 %s 失败: %w", p, err)
			}
			continue
		}
		signer, err := parseKey(data, h.Name)
		if err != nil {
			if h.Key != "" && len(methods) == 0 {
				return nil, cleanup, fmt.Errorf("解析私钥 %s 失败（带口令的私钥请设置环境变量 %s）: %w", p, KeyPassphraseEnvName(h.Name), err)
			}
			continue
		}
		methods = append(methods, ssh.PublicKeys(signer))
		break
	}

	if len(methods) == 0 {
		return nil, cleanup, fmt.Errorf("主机 %s 没有可用凭据：请在 deploy.yaml 配置 key、启动 ssh-agent，或设置环境变量 %s", h.Name, PasswordEnvName(h.Name))
	}
	return methods, cleanup, nil
}

// agentAuth 连接本机 ssh-agent，返回认证方式与关闭函数；agent 不可用时返回 nil。
func agentAuth() (ssh.AuthMethod, func()) {
	conn, err := dialAgent()
	if err != nil {
		return nil, nil
	}
	ag := agent.NewClient(conn)
	// 用回调方式延迟取公钥，agent 里没有密钥时不影响后续私钥认证
	return ssh.PublicKeysCallback(ag.Signers), func() { conn.Close() }
}

// parseKey 解析私钥；带口令的私钥从环境变量读取口令后重试。
func parseKey(data []byte, hostName string) (ssh.Signer, error) {
	signer, err := ssh.ParsePrivateKey(data)
	if err == nil {
		return signer, nil
	}
	if _, ok := err.(*ssh.PassphraseMissingError); !ok {
		return nil, err
	}
	pass := keyPassphrase(hostName)
	if pass == "" {
		return nil, err
	}
	return ssh.ParsePrivateKeyWithPassphrase(data, []byte(pass))
}

// keyPassphrase 读取私钥口令环境变量，主机专属变量优先于全局变量。
func keyPassphrase(hostName string) string {
	if v := os.Getenv(KeyPassphraseEnvName(hostName)); v != "" {
		return v
	}
	return os.Getenv("DEPLOYKIT_KEY_PASSPHRASE")
}

// KeyPassphraseEnvName 返回主机专属私钥口令环境变量名，如 DEPLOYKIT_KEY_PASSPHRASE_TEST_1。
func KeyPassphraseEnvName(hostName string) string {
	return "DEPLOYKIT_KEY_PASSPHRASE_" + envNameSuffix(hostName)
}

// password 读取环境变量中的密码，主机专属变量优先于全局变量。
func password(h config.Host) string {
	if v := os.Getenv(PasswordEnvName(h.Name)); v != "" {
		return v
	}
	return os.Getenv("DEPLOYKIT_PASSWORD")
}

// PasswordEnvName 返回主机专属密码环境变量名，如 DEPLOYKIT_PASSWORD_TEST_1。
func PasswordEnvName(hostName string) string {
	return "DEPLOYKIT_PASSWORD_" + envNameSuffix(hostName)
}

// envNameSuffix 把主机名转成环境变量后缀：大写，非字母数字替换为下划线。
func envNameSuffix(hostName string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(hostName) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func expandHome(p string) (string, error) {
	if !strings.HasPrefix(p, "~") {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, strings.TrimPrefix(p, "~")), nil
}

// hostKeyCallback 有 known_hosts 时严格校验主机指纹，否则跳过（内网首次连接场景）。
func hostKeyCallback() ssh.HostKeyCallback {
	home, err := os.UserHomeDir()
	if err == nil {
		kh := filepath.Join(home, ".ssh", "known_hosts")
		if _, err := os.Stat(kh); err == nil {
			cb, err := knownhosts.New(kh)
			if err == nil {
				return cb
			}
			// 存在但解析失败时不能静默跳过校验，至少给出明确告警
			fmt.Fprintf(os.Stderr, "[deploykit] 警告: 解析 known_hosts 失败，本次跳过主机指纹校验: %v\n", err)
		}
	}
	return ssh.InsecureIgnoreHostKey()
}
