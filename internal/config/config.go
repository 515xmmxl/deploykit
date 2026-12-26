package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config 对应业务项目根目录下的 deploy.yaml。
type Config struct {
	Name   string `yaml:"name"`
	Build  Build  `yaml:"build"`
	Remote Remote `yaml:"remote"`
	Hosts  []Host `yaml:"hosts"`

	// RootDir 是 deploy.yaml 所在目录（项目根），构建命令在此执行；不写入 yaml。
	RootDir string `yaml:"-"`
}

type Build struct {
	// Command 为空表示跳过本地构建。
	Command  string `yaml:"command"`
	Artifact string `yaml:"artifact"`
}

type Remote struct {
	Dir          string      `yaml:"dir"`
	Stop         string      `yaml:"stop"`
	Start        string      `yaml:"start"`
	HealthCheck  HealthCheck `yaml:"healthCheck"`
	KeepReleases int         `yaml:"keepReleases"`
}

type HealthCheck struct {
	Command  string   `yaml:"command"`
	Retries  int      `yaml:"retries"`
	Interval Duration `yaml:"interval"`
}

type Host struct {
	Name string `yaml:"name"`
	// SSHHost 复用 ~/.ssh/config 里的 Host 别名（如 oa-test），
	// 用它补全 ip/user/port/key，适合多台电脑共享同一份 SSH 配置。
	SSHHost string   `yaml:"sshHost"`
	IP      string   `yaml:"ip"`
	Port    int      `yaml:"port"`
	User    string   `yaml:"user"`
	Key     string   `yaml:"key"`
	Tags    []string `yaml:"tags"`
}

// Duration 让 yaml 里可以写 "2s" 这样的时长。
type Duration time.Duration

func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	var raw string
	if err := node.Decode(&raw); err != nil {
		return fmt.Errorf("时长格式错误: %w", err)
	}
	v, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("时长格式错误 %q: %w", raw, err)
	}
	*d = Duration(v)
	return nil
}

// Load 读取并校验 deploy.yaml，同时补全默认值。
func Load(path string) (*Config, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("读取配置失败: %w", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	cfg.RootDir = filepath.Dir(abs)
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Name == "" {
		c.Name = filepath.Base(c.RootDir)
	}
	if c.Remote.KeepReleases == 0 {
		c.Remote.KeepReleases = 3
	}
	if c.Remote.HealthCheck.Retries == 0 {
		c.Remote.HealthCheck.Retries = 10
	}
	if c.Remote.HealthCheck.Interval == 0 {
		c.Remote.HealthCheck.Interval = Duration(2 * time.Second)
	}
	for i := range c.Hosts {
		h := &c.Hosts[i]
		// sshHost 别名先补连接参数，再套默认值：deploy.yaml 里显式写的字段始终优先
		if h.SSHHost != "" {
			if alias, ok := resolveSSHAlias(h.SSHHost); ok {
				if h.IP == "" {
					h.IP = alias.HostName
				}
				if h.User == "" {
					h.User = alias.User
				}
				if h.Port == 0 {
					h.Port = alias.Port
				}
				if h.Key == "" {
					h.Key = alias.IdentityFile
				}
			}
			if h.IP == "" {
				h.IP = h.SSHHost
			}
		}
		if h.Port == 0 {
			h.Port = 22
		}
		if h.User == "" {
			h.User = "root"
		}
		if h.Name == "" {
			h.Name = h.IP
		}
	}
}

func (c *Config) validate() error {
	if c.Build.Artifact == "" {
		return fmt.Errorf("deploy.yaml 缺少 build.artifact（构建产物路径）")
	}
	if c.Remote.Dir == "" {
		return fmt.Errorf("deploy.yaml 缺少 remote.dir（远端部署目录）")
	}
	if c.Remote.Start == "" {
		return fmt.Errorf("deploy.yaml 缺少 remote.start（远端启服命令）")
	}
	if len(c.Hosts) == 0 {
		return fmt.Errorf("deploy.yaml 缺少 hosts（目标主机列表）")
	}
	seen := make(map[string]bool, len(c.Hosts))
	for _, h := range c.Hosts {
		if h.IP == "" {
			return fmt.Errorf("主机 %q 缺少 ip", h.Name)
		}
		if seen[h.Name] {
			return fmt.Errorf("主机名重复: %s", h.Name)
		}
		seen[h.Name] = true
	}
	return nil
}

// SelectHosts 按标签、主机名或 IP 选择目标主机，多个条件取并集并去重。
func (c *Config) SelectHosts(targets []string) ([]Host, error) {
	if len(targets) == 0 {
		return nil, fmt.Errorf("请指定目标标签或主机名，例如: deploykit up test")
	}
	seen := make(map[string]bool)
	var selected []Host
	var unmatched []string
	for _, target := range targets {
		matched := false
		for _, h := range c.Hosts {
			if h.Name == target || h.IP == target || containsString(h.Tags, target) {
				matched = true
				if !seen[h.Name] {
					seen[h.Name] = true
					selected = append(selected, h)
				}
			}
		}
		if !matched {
			unmatched = append(unmatched, target)
		}
	}
	if len(unmatched) > 0 {
		return nil, fmt.Errorf("未找到匹配的主机或标签: %s", strings.Join(unmatched, ", "))
	}
	return selected, nil
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
