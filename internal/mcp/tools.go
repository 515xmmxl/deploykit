package mcp

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/515xmmxl/deploykit/internal/config"
	"github.com/515xmmxl/deploykit/internal/deploy"
)

// maxOutput 限制回传给 agent 的日志长度，避免构建/部署长日志挤占上下文。
const maxOutput = 16000

// toolSpec 对应 tools/list 返回的工具定义（MCP Tool 数据结构）。
type toolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

var toolSpecs = []toolSpec{
	{
		Name:        "deploy_plan",
		Description: "打印部署计划（等价 deploykit up --dry-run）：目标主机、上传路径、备份目录、启停与健康检查命令。不构建、不连接主机、不改动任何文件。",
		InputSchema: objectSchema(map[string]any{"hosts": hostsSchema()}),
	},
	{
		Name:        "deploy_run",
		Description: "执行部署：本地构建 → 上传产物 → 备份旧包 → 停服 → 启服 → 健康检查。会改动远端线上文件并重启服务，执行前应先确认目标主机。",
		InputSchema: objectSchema(map[string]any{
			"hosts":        hostsSchema(),
			"skipBuild":    boolSchema("跳过本地构建，直接上传已有产物"),
			"autoRollback": boolSchema("启服或健康检查失败时自动恢复本次备份并重启"),
		}),
	},
	{
		Name:        "deploy_status",
		Description: "查看远端产物文件、运行进程与最近备份（只读，不修改任何文件）。",
		InputSchema: objectSchema(map[string]any{"hosts": hostsSchema()}),
	},
	{
		Name:        "deploy_rollback",
		Description: "回滚到最近一次备份并重启服务，会消费掉该备份（连续回滚可继续回退）。",
		InputSchema: objectSchema(map[string]any{"hosts": hostsSchema()}),
	},
}

// executor 串行执行工具调用；部署本身不适合并发，因此 MCP 请求也按顺序处理。
type executor struct {
	file    string // deploy.yaml 路径，相对路径基于 MCP 客户端启动时的工作目录
	version string // 与 CLI 共享同一版本号，握手时回报给客户端
}

// runTool 执行工具，返回文本、是否失败、工具是否存在。
func (ex *executor) runTool(name string, args map[string]any) (text string, isError, known bool) {
	if !isTool(name) {
		return "", false, false
	}
	cfg, hosts, err := ex.loadAndSelect(args)
	if err != nil {
		return err.Error(), true, true
	}

	log := &syncBuffer{}
	opts := deploy.Options{
		Config:       cfg,
		Hosts:        hosts,
		Out:          log,
		DryRun:       name == "deploy_plan",
		AutoRollback: boolArg(args["autoRollback"]),
	}

	var runErr error
	switch name {
	case "deploy_plan":
		// dry-run 只打印计划，跳过构建与连接
		runErr = deploy.Deploy(opts, true)
	case "deploy_run":
		runErr = deploy.Deploy(opts, boolArg(args["skipBuild"]))
	case "deploy_status":
		runErr = deploy.Status(opts)
	case "deploy_rollback":
		runErr = deploy.Rollback(opts)
	}

	text = truncate(log.String())
	if runErr != nil {
		text = strings.TrimRight(text, "\n")
		if text != "" {
			text += "\n"
		}
		return text + "[ERROR] " + runErr.Error(), true, true
	}
	return text, false, true
}

// loadAndSelect 读取配置并解析目标主机；未指定 hosts 时作用于全部主机。
func (ex *executor) loadAndSelect(args map[string]any) (*config.Config, []config.Host, error) {
	cfg, err := config.Load(ex.file)
	if err != nil {
		return nil, nil, err
	}
	targets := stringSlice(args["hosts"])
	if len(targets) == 0 {
		return cfg, cfg.Hosts, nil
	}
	hosts, err := cfg.SelectHosts(targets)
	if err != nil {
		return nil, nil, err
	}
	return cfg, hosts, nil
}

func isTool(name string) bool {
	for _, spec := range toolSpecs {
		if spec.Name == name {
			return true
		}
	}
	return false
}

func hostsSchema() map[string]any {
	return map[string]any{
		"type":        "array",
		"items":       map[string]any{"type": "string"},
		"description": "目标标签、主机名或 IP，可多选；省略表示全部主机",
	}
}

func boolSchema(description string) map[string]any {
	return map[string]any{"type": "boolean", "description": description}
}

func objectSchema(props map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": props}
}

// stringSlice 兼容 agent 传 []string 或单个 string 两种写法。
func stringSlice(v any) []string {
	switch val := v.(type) {
	case string:
		if val == "" {
			return nil
		}
		return []string{val}
	case []any:
		out := make([]string, 0, len(val))
		for _, item := range val {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func boolArg(v any) bool {
	b, _ := v.(bool)
	return b
}

// truncate 超长时保留首尾各一半，中间标注省略字节数；切点对齐 UTF-8 字符边界，避免中文截断成乱码。
func truncate(s string) string {
	if len(s) <= maxOutput {
		return s
	}
	half := maxOutput / 2
	headEnd := half
	for headEnd > 0 && !utf8.RuneStart(s[headEnd]) {
		headEnd--
	}
	tailStart := len(s) - half
	for tailStart < len(s) && !utf8.RuneStart(s[tailStart]) {
		tailStart++
	}
	return s[:headEnd] + fmt.Sprintf("\n...（已省略 %d 字节）...\n", tailStart-headEnd) + s[tailStart:]
}

// syncBuffer 收集部署日志：pipeline 会并发写 Out（每台主机一个 goroutine），必须加锁。
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
