package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/515xmmxl/deploykit/internal/config"
	"github.com/515xmmxl/deploykit/internal/deploy"
	"github.com/515xmmxl/deploykit/internal/install"
	"github.com/515xmmxl/deploykit/internal/mcp"
)

// 需要带值的选项名，用于拆分选项与位置参数。
var valueFlags = map[string]bool{"file": true, "f": true}

// version 由发布流水线通过 -ldflags "-X main.version=..." 注入，本地构建显示 dev。
var version = "dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "init":
		err = runInit(os.Args[2:])
	case "up":
		err = runUp(os.Args[2:])
	case "rollback":
		err = runRollback(os.Args[2:])
	case "status":
		err = runStatus(os.Args[2:])
	case "hosts":
		err = runHosts(os.Args[2:])
	case "targets":
		err = runTargets(os.Args[2:])
	case "mcp":
		err = runMCP(os.Args[2:])
	case "install":
		err = runInstall(os.Args[2:])
	case "version", "-v", "--version":
		fmt.Println(version)
		return
	case "help", "-h", "--help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "\n[ERROR] %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`deploykit - 通过 SSH 快速部署应用

用法:
  deploykit init [--file deploy.yaml]                 在当前目录生成 deploy.yaml 模板
  deploykit up <tag|主机名|IP>... [选项]               构建并部署到目标主机
  deploykit rollback <tag|主机名|IP>... [选项]         回滚到上一份备份并重启
  deploykit status <tag|主机名|IP>... [选项]           查看产物、进程与备份
  deploykit hosts [--file deploy.yaml]                列出全部主机并测试 SSH 连通性
  deploykit targets [--json]                          列出配置里的主机（--json 供插件读取）
  deploykit mcp [--file deploy.yaml] [--workdir 目录]  以 MCP stdio server 运行，供 agent 调用
  deploykit install [--dry-run]                        把自身所在目录加入用户 PATH
  deploykit version                                   显示版本号

mcp 说明:
  stdin/stdout 上使用 JSON-RPC 2.0（每行一条消息），暴露工具：
  deploy_plan / deploy_run / deploy_status / deploy_rollback

up 选项:
  --file string        配置文件路径（默认 deploy.yaml）
  --all                作用于配置里的全部主机（插件不选目标时使用）
  --skip-build         跳过本地构建，直接上传已有产物
  --skip-upload        不传产物、不备份，直接用远端现有包重启
  --dry-run            只打印部署计划，不连接主机
  --auto-rollback      start 或健康检查失败时自动恢复本次备份并重启

rollback / status 也支持 --all。
`)
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	file := fs.String("file", "deploy.yaml", "生成的配置文件名")
	_ = fs.Parse(args)

	if _, err := os.Stat(*file); err == nil {
		return fmt.Errorf("%s 已存在，请先备份或改名", *file)
	}
	if err := os.WriteFile(*file, config.Template, 0o644); err != nil {
		return err
	}
	fmt.Printf("已生成 %s，修改主机与启停命令后执行: deploykit up <tag>\n", *file)
	return nil
}

func runUp(args []string) error {
	fs := flag.NewFlagSet("up", flag.ExitOnError)
	file := fs.String("file", "deploy.yaml", "配置文件路径")
	all := fs.Bool("all", false, "作用于配置里的全部主机")
	skipBuild := fs.Bool("skip-build", false, "跳过本地构建，直接上传已有产物")
	skipUpload := fs.Bool("skip-upload", false, "不传产物，直接用远端现有包重启")
	dryRun := fs.Bool("dry-run", false, "只打印部署计划，不连接主机")
	autoRollback := fs.Bool("auto-rollback", false, "start 或健康检查失败时自动恢复本次备份并重启")
	flags, targets := splitArgs(args, valueFlags)
	_ = fs.Parse(flags)

	cfg, hosts, err := loadAndSelect(*file, targets, *all)
	if err != nil {
		return err
	}
	return deploy.Deploy(deploy.Options{
		Config:       cfg,
		Hosts:        hosts,
		Out:          os.Stdout,
		DryRun:       *dryRun,
		AutoRollback: *autoRollback,
		SkipUpload:   *skipUpload,
	}, *skipBuild)
}

func runRollback(args []string) error {
	fs := flag.NewFlagSet("rollback", flag.ExitOnError)
	file := fs.String("file", "deploy.yaml", "配置文件路径")
	all := fs.Bool("all", false, "作用于配置里的全部主机")
	flags, targets := splitArgs(args, valueFlags)
	_ = fs.Parse(flags)

	cfg, hosts, err := loadAndSelect(*file, targets, *all)
	if err != nil {
		return err
	}
	return deploy.Rollback(deploy.Options{Config: cfg, Hosts: hosts, Out: os.Stdout})
}

func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	file := fs.String("file", "deploy.yaml", "配置文件路径")
	all := fs.Bool("all", false, "作用于配置里的全部主机")
	flags, targets := splitArgs(args, valueFlags)
	_ = fs.Parse(flags)

	cfg, hosts, err := loadAndSelect(*file, targets, *all)
	if err != nil {
		return err
	}
	return deploy.Status(deploy.Options{Config: cfg, Hosts: hosts, Out: os.Stdout})
}

func runHosts(args []string) error {
	fs := flag.NewFlagSet("hosts", flag.ExitOnError)
	file := fs.String("file", "deploy.yaml", "配置文件路径")
	flags, _ := splitArgs(args, valueFlags)
	_ = fs.Parse(flags)

	cfg, err := config.Load(*file)
	if err != nil {
		return err
	}
	return deploy.Hosts(deploy.Options{Config: cfg, Hosts: cfg.Hosts, Out: os.Stdout})
}

// runMCP 启动 MCP stdio server；客户端通常会把工作目录设成业务项目根，
// 因此 deploy.yaml 默认按相对路径读取，必要时用 --workdir 显式切换。
func runMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	file := fs.String("file", "deploy.yaml", "配置文件路径")
	workdir := fs.String("workdir", "", "切换到该目录后再读取配置")
	_ = fs.Parse(args)

	if *workdir != "" {
		if err := os.Chdir(*workdir); err != nil {
			return fmt.Errorf("切换到工作目录失败: %w", err)
		}
	}
	return mcp.Serve(*file, version)
}

// runTargets 只读列出配置里的主机；--json 供 Orca 插件等程序消费，不连接 SSH。
func runTargets(args []string) error {
	fs := flag.NewFlagSet("targets", flag.ExitOnError)
	file := fs.String("file", "deploy.yaml", "配置文件路径")
	asJSON := fs.Bool("json", false, "以 JSON 输出")
	flags, _ := splitArgs(args, valueFlags)
	_ = fs.Parse(flags)

	cfg, err := config.Load(*file)
	if err != nil {
		return err
	}
	if *asJSON {
		payload := struct {
			RemoteDir string     `json:"remoteDir"`
			Hosts     []hostJSON `json:"hosts"`
		}{RemoteDir: cfg.Remote.Dir, Hosts: make([]hostJSON, 0, len(cfg.Hosts))}
		for _, h := range cfg.Hosts {
			payload.Hosts = append(payload.Hosts, hostJSON{Name: h.Name, IP: h.IP, User: h.User, Port: h.Port, Tags: h.Tags})
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}
	for _, h := range cfg.Hosts {
		tags := ""
		if len(h.Tags) > 0 {
			tags = " tags=" + strings.Join(h.Tags, ",")
		}
		fmt.Printf("%s\t%s@%s:%d%s\n", h.Name, h.User, h.IP, h.Port, tags)
	}
	return nil
}

// hostJSON 是小写键名的输出结构，避免直接序列化配置结构体时暴露 YAML 字段名。
type hostJSON struct {
	Name string   `json:"name"`
	IP   string   `json:"ip"`
	User string   `json:"user"`
	Port int      `json:"port"`
	Tags []string `json:"tags,omitempty"`
}

// runInstall 把 deploykit 所在目录写入用户 PATH，省去手工 setx 的步骤。
func runInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "只打印将要做的操作")
	_ = fs.Parse(args)
	return install.Run(*dryRun)
}

// splitArgs 把选项与位置参数分开，支持 `up test --dry-run` 这种选项写在参数后面的写法
// （标准 flag 包遇到第一个非选项参数就停止解析）。
func splitArgs(args []string, withValue map[string]bool) (flags, positional []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			positional = append(positional, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimLeft(a, "-")
		if !strings.Contains(name, "=") && withValue[name] && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return flags, positional
}

// loadAndSelect 读取配置并解析目标主机；all 为真且未给目标时作用于全部主机。
func loadAndSelect(file string, targets []string, all bool) (*config.Config, []config.Host, error) {
	cfg, err := config.Load(file)
	if err != nil {
		return nil, nil, err
	}
	if all && len(targets) == 0 {
		return cfg, cfg.Hosts, nil
	}
	hosts, err := cfg.SelectHosts(targets)
	if err != nil {
		return nil, nil, err
	}
	return cfg, hosts, nil
}
