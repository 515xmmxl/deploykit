//go:build windows

package sshx

import (
	"net"
	"os"
	"strings"

	"github.com/Microsoft/go-winio"
)

// dialAgent 连接本机 ssh-agent。Windows OpenSSH agent 是命名管道，
// 未设置 SSH_AUTH_SOCK 时默认使用 \\.\pipe\openssh-ssh-agent。
func dialAgent() (net.Conn, error) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		sock = `\\.\pipe\openssh-ssh-agent`
	}
	if strings.HasPrefix(sock, `\\.\pipe\`) {
		return winio.DialPipe(sock, nil)
	}
	return net.Dial("unix", sock)
}
