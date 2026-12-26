package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// sshAlias 是从 ~/.ssh/config 里解析出的连接参数，只保留 deploykit 用到的四类。
type sshAlias struct {
	HostName     string
	User         string
	Port         int
	IdentityFile string
}

// sshBlock 是 ssh config 里的一个 Host 块。
type sshBlock struct {
	patterns []string
	values   map[string]string
}

// resolveSSHAlias 读取默认位置的 ssh config，按别名取连接参数。
// 复用用户已经维护好的 SSH 配置，避免在 deploy.yaml 里重复写主机信息。
func resolveSSHAlias(alias string) (sshAlias, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return sshAlias{}, false
	}
	blocks, err := parseSSHConfig(filepath.Join(home, ".ssh", "config"), 0)
	if err != nil {
		return sshAlias{}, false
	}
	return lookupSSHAlias(blocks, alias)
}

// parseSSHConfig 解析 OpenSSH 客户端配置；depth 限制 Include 递归层数，防止自引用。
func parseSSHConfig(path string, depth int) ([]*sshBlock, error) {
	if depth > 3 {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var blocks []*sshBlock
	var current *sshBlock
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value := splitSSHConfigLine(line)
		switch strings.ToLower(key) {
		case "host":
			current = &sshBlock{patterns: strings.Fields(value), values: map[string]string{}}
			blocks = append(blocks, current)
		case "include":
			for _, pattern := range strings.Fields(value) {
				for _, included := range globSSHConfig(resolveSSHIncludePath(pattern)) {
					nested, err := parseSSHConfig(included, depth+1)
					if err != nil {
						continue
					}
					blocks = append(blocks, nested...)
				}
			}
		case "hostname", "user", "port", "identityfile":
			// 同一块内重复出现的参数以第一次为准，与 OpenSSH 行为一致
			if current == nil {
				continue
			}
			if _, exists := current.values[strings.ToLower(key)]; !exists {
				current.values[strings.ToLower(key)] = value
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return blocks, nil
}

// lookupSSHAlias 按「先匹配先赢」汇总参数：具体 Host 在前、Host * 兜底时能正确合并。
func lookupSSHAlias(blocks []*sshBlock, alias string) (sshAlias, bool) {
	var out sshAlias
	matched := false
	for _, block := range blocks {
		if !matchSSHPatterns(block.patterns, alias) {
			continue
		}
		matched = true
		if out.HostName == "" {
			out.HostName = block.values["hostname"]
		}
		if out.User == "" {
			out.User = block.values["user"]
		}
		if out.IdentityFile == "" {
			out.IdentityFile = block.values["identityfile"]
		}
		if out.Port == 0 {
			if port, err := strconv.Atoi(block.values["port"]); err == nil {
				out.Port = port
			}
		}
	}
	return out, matched
}

// matchSSHPatterns 支持 * 与 ? 通配和 ! 否定；大小写不敏感，照顾 Windows 用户习惯。
func matchSSHPatterns(patterns []string, alias string) bool {
	matched := false
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		negate := strings.HasPrefix(pattern, "!")
		pattern = strings.TrimPrefix(pattern, "!")
		ok, err := filepath.Match(strings.ToLower(pattern), strings.ToLower(alias))
		if err != nil || !ok {
			continue
		}
		if negate {
			return false
		}
		matched = true
	}
	return matched
}

// splitSSHConfigLine 兼容 "Key value" 与 "Key=value" 两种写法。
func splitSSHConfigLine(line string) (string, string) {
	line = strings.TrimSpace(line)
	if i := strings.IndexAny(line, " \t"); i > 0 {
		value := strings.TrimSpace(line[i+1:])
		value = strings.TrimSpace(strings.TrimPrefix(value, "="))
		return line[:i], value
	}
	if i := strings.Index(line, "="); i > 0 {
		return line[:i], strings.TrimSpace(line[i+1:])
	}
	return line, ""
}

// expandSSHPath 展开 ~ 前缀；Include 里常见 ~/.ssh/config.d/*。
func expandSSHPath(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") && !strings.HasPrefix(path, `~\`) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), string(os.PathSeparator)))
}

// resolveSSHIncludePath 解析 Include 路径：按 OpenSSH 规则，相对路径相对于 ~/.ssh 而不是当前目录。
func resolveSSHIncludePath(pattern string) string {
	expanded := expandSSHPath(pattern)
	if filepath.IsAbs(expanded) {
		return expanded
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return expanded
	}
	return filepath.Join(home, ".ssh", expanded)
}

// globSSHConfig 展开通配路径；没有通配符时按原样返回，交给 os.Open 报错。
func globSSHConfig(pattern string) []string {
	if !strings.ContainsAny(pattern, "*?[") {
		return []string{pattern}
	}
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil
	}
	return matches
}
