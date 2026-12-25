//go:build !windows

package sshx

import (
	"errors"
	"net"
	"os"
)

// dialAgent 连接 Unix 域套接字形式的本机 ssh-agent。
func dialAgent() (net.Conn, error) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return nil, errors.New("未设置 SSH_AUTH_SOCK")
	}
	return net.Dial("unix", sock)
}
