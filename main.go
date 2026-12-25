package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"deploykit/internal/config"
	"deploykit/internal/deploy"
)

// 需要带值的选项名，用于拆分选项与位置参数。
var valueFlags = map[string]bool{"file": true, "f": true}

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

up 选项:
  --file string        配置文件路径（默认 deploy.yaml）
  --skip-build         跳过本地构建，直接上传已有产物
  --dry-run            只打印部署计划，不连接主机
  --auto-rollback      start 或健康检查失败时自动恢复本次备份并重启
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
	skipBuild := fs.Bool("skip-build", false, "跳过本地构建，直接上传已有产物")
	dryRun := fs.Bool("dry-run", false, "只打印部署计划，不连接主机")
	autoRollback := fs.Bool("auto-rollback", false, "start 或健康检查失败时自动恢复本次备份并重启")
	flags, targets := splitArgs(args, valueFlags)
	_ = fs.Parse(flags)

	cfg, hosts, err := loadAndSelect(*file, targets)
	if err != nil {
		return err
	}

	artifact := cfg.Build.Artifact
	if !filepath.IsAbs(artifact) {
		artifact = filepath.Join(cfg.RootDir, artifact)
	}
	if !*dryRun {
		if *skipBuild {
			if _, err := os.Stat(artifact); err != nil {
				return fmt.Errorf("指定了 --skip-build，但构建产物不存在: %s", artifact)
			}
		} else if artifact, err = deploy.Build(cfg, os.Stdout); err != nil {
			return err
		}
	}

	return deploy.Up(deploy.Options{
		Config:       cfg,
		Hosts:        hosts,
		Out:          os.Stdout,
		ArtifactPath: artifact,
		DryRun:       *dryRun,
		AutoRollback: *autoRollback,
	})
}

func runRollback(args []string) error {
	fs := flag.NewFlagSet("rollback", flag.ExitOnError)
	file := fs.String("file", "deploy.yaml", "配置文件路径")
	flags, targets := splitArgs(args, valueFlags)
	_ = fs.Parse(flags)

	cfg, hosts, err := loadAndSelect(*file, targets)
	if err != nil {
		return err
	}
	return deploy.Rollback(deploy.Options{Config: cfg, Hosts: hosts, Out: os.Stdout})
}

func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	file := fs.String("file", "deploy.yaml", "配置文件路径")
	flags, targets := splitArgs(args, valueFlags)
	_ = fs.Parse(flags)

	cfg, hosts, err := loadAndSelect(*file, targets)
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

func loadAndSelect(file string, targets []string) (*config.Config, []config.Host, error) {
	cfg, err := config.Load(file)
	if err != nil {
		return nil, nil, err
	}
	hosts, err := cfg.SelectHosts(targets)
	if err != nil {
		return nil, nil, err
	}
	return cfg, hosts, nil
}
