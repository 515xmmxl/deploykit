# AGENTS.md - deploykit

## 项目

| 属性 | 值 |
|---|---|
| 定位 | 类 Alibaba Cloud Toolkit "Deploy to Host" 的 SSH 快速部署 CLI |
| 语言 | Go（go.mod 声明 go 1.26.0；本机无全局 go，用项目内便携工具链 `.tools/go` 1.27.5） |
| 模块名 | `deploykit` |
| 入口 | `main.go`（init / up / rollback / status / hosts / mcp） |
| 详细设计 | [docs/design.md](docs/design.md)（**动手前先读**，含配置规格、流程、决策、待办） |

独立项目，不依赖 SpringAI，不要改动 `d:\projects\myapps\SpringAI`。

## 结构

```
main.go                        CLI 入口与参数拆分（splitArgs 支持选项后置）
internal/config/               deploy.yaml 解析、默认值、校验、SelectHosts、ssh config 别名、embed 模板
internal/sshx/                 SSH/SFTP 封装、认证（key/环境变量密码）、known_hosts
internal/deploy/               构建、部署、回滚、状态、并发与日志
internal/mcp/                  MCP stdio server（JSON-RPC 2.0）与 4 个部署工具
orca-plugin/                   Orca 插件目录（本地安装选它；仓库根装会超体积限制）
  orca-plugin.json             清单（trusted-worker + 侧边栏面板 + 状态栏）
  main.mjs                     worker：定位工作区、spawn deploykit、日志回流、通知
  panel.html                   侧边栏面板（原生 HTML，无构建步骤）
vscode-plugin/                 VS Code 插件壳（无构建步骤，复用 orca-plugin/panel.html）
  package.json                 清单（侧边栏 WebView、命令、设置）
  extension.js                 扩展入口与 WebView 消息桥接
  lib/                         配置/二进制探测、任务服务、面板主题注入
skills/deploy/SKILL.md         agent skill（说明何时调用、标准流程与安全边界）
README.md / README.en.md       中文/英文说明与配置参考
LICENSE                        MIT
.github/workflows/             CI（三平台 build+test）与 Release（GoReleaser）
.goreleaser.yaml               多平台二进制打包配置
docs/design.md                 设计方案与待办
docs/usage.md                  下载与使用指南（CLI / MCP / Skill / Orca 插件）
```

## 构建与验证

```powershell
# 项目根有便携工具链时用它；若本机已装 go 可直接 go build
& .\.tools\go\bin\go.exe build -o deploykit.exe .
& .\.tools\go\bin\go.exe test ./...
.\deploykit.exe help
```

- 便携 Go 解压在 `.tools/go`（已 gitignore，不入库，勿删除重建）；不要装到 C 盘。
- 透明加密驱动：`go vet ./...` 会因 `vet.exe` 读到密文报 `expected 'package', found '%'`，**不是代码错误**，可跳过。
- Trae 沙箱内 `go build` 会读密文，需非沙箱模式或本机 PowerShell 构建。
- 依赖拉取卡住时用 `$env:GOPROXY='https://goproxy.cn,direct'`。
- 密码只走环境变量 `DEPLOYKIT_PASSWORD_<主机名大写>` / `DEPLOYKIT_PASSWORD`，不要写进 yaml。
- 带口令私钥的口令走 `DEPLOYKIT_KEY_PASSPHRASE_<主机名大写>` / `DEPLOYKIT_KEY_PASSPHRASE`；认证顺序：密码 > ssh-agent > 私钥。

## 规范

- 中文回答、中文注释；注释解释为什么。
- 不引入 cobra 等新框架；标准库 `flag` + 子命令分发。
- 单文件尽量不超过 500 行；集合操作优先标准库/Stream 风格。
- 改配置结构时同步更新 `internal/config/templates/deploy.yaml` 与 `docs/design.md`。
- 部署配置 `deploy.yaml` 属于业务项目，不入库（已在 `.gitignore`）。
- 当前阶段：阶段 1（MCP + skill）、阶段 2（Orca 插件壳）、开源最小包（README/LICENSE/CI/GoReleaser/单测/sshHost 别名）主体完成，待真实环境联调与发布，详见 docs/design.md 第 9 节。
- module 路径为 `github.com/515xmmxl/deploykit`，新增内部包用这个前缀 import；发布靠打 `v*` 标签或 Actions 页面手动运行 `release` 工作流（版本号留空自动补丁号 +1），由 GoReleaser 发布。
