# deploykit

> 一条命令，把本地构建产物部署到远程主机：构建 → 上传 → 备份 → 停服 → 启服 → 健康检查。

对标 Alibaba Cloud Toolkit 的 *Deploy to Host*，但它是**独立的单文件 CLI**：不绑定 IDE、不需要在服务器装 agent、不需要 Python/Java 运行时。Windows / macOS / Linux 本地都能用，目标机只需 SSH 可达。

[English](README.en.md) | 中文

下载文件怎么选、CLI / MCP / Skill / Orca 插件各自怎么安装使用，见 [下载与使用指南](docs/usage.md)。

## 特性

- **一条命令完成部署**：`deploykit up test`
- **原子替换**：先传临时目录再 `mv`，上传中断不会写坏线上包
- **自动备份与回滚**：每次部署保留旧版本，`rollback` 一键回退；`--auto-rollback` 在启服或健康检查失败时自动恢复
- **dry-run**：`up --dry-run` 只打印计划，不连接主机
- **多主机并发**：按标签/主机名/IP 选择目标，并发执行并汇总结果
- **凭据不落盘**：密码走环境变量，私钥可复用 `~/.ssh/config` 或 ssh-agent
- **MCP 支持**：`deploykit mcp` 让 AI agent 直接调用部署工具
- **可选 Orca 插件**：侧边栏面板、实时日志、桌面通知；在 Orca 里从文件夹安装克隆后的 `orca-plugin/` 目录。deploykit 装进 `PATH`（或放在项目根目录）后插件会自动找到，无需填路径

## 安装

从 [Releases](../../releases/latest) 下载对应平台的压缩包，解压后运行一次：

```bash
./deploykit install     # 把自身所在目录加入用户 PATH（Windows 写 HKCU，Unix 追加 shell rc）
```

新开终端即可直接使用；也可以手动把 `deploykit`（Windows 为 `deploykit.exe`）放进 `PATH`。

也可以直接用 Go 安装（需要 Go 1.26+）：

```bash
go install github.com/515xmmxl/deploykit@latest
```

从源码构建：

```bash
git clone https://github.com/515xmmxl/deploykit.git
cd deploykit
go build -o deploykit .
./deploykit help
```

**Orca 插件（可选）**：从 [Releases](../../releases/latest) 下载插件包，解压后打开 Orca → Settings → Plugins → Install from folder，选解压出的目录。两种包：

- `deploykit-orca-plugin_<版本>_<系统>_<架构>.zip`：内置同版本 CLI，**解压即用**，不用装 CLI、不用配 PATH
- `deploykit-orca-plugin_<版本>.zip`：轻量版，只含插件脚本，需要本机已有 deploykit（PATH 或插件设置）

## 快速开始

在业务项目根目录（与 `pom.xml` / `package.json` 同级）：

```bash
deploykit init          # 生成 deploy.yaml 模板
# 修改 hosts、remote.dir、启停命令
deploykit hosts         # 测试所有主机 SSH 连通性
deploykit up test --dry-run   # 先看计划
deploykit up test             # 真正部署
```

## 配置（deploy.yaml）

| 字段 | 说明 | 默认值 |
|---|---|---|
| `name` | 项目名，仅展示用 | 配置所在目录名 |
| `build.command` | 本地构建命令，在配置所在目录执行；留空跳过 | 空 |
| `build.artifact` | 构建产物路径（相对项目根或绝对路径），**必填** | - |
| `remote.dir` | 远端部署目录（产物与启停脚本所在目录），**必填** | - |
| `remote.stop` | 远端停服命令，在 `remote.dir` 下执行 | 空 |
| `remote.start` | 远端启服命令，**必填** | - |
| `remote.healthCheck.command` | 健康检查命令，为空跳过 | 空 |
| `remote.healthCheck.retries` | 健康检查重试次数 | 10 |
| `remote.healthCheck.interval` | 重试间隔（`2s`） | 2s |
| `remote.keepReleases` | 保留最近几份备份 | 3 |
| `hosts[].name` | 主机名，用于日志与选择 | 等于 ip |
| `hosts[].sshHost` | 复用 `~/.ssh/config` 的 Host 别名 | 空 |
| `hosts[].ip` | 主机地址（用了 `sshHost` 可省略） | - |
| `hosts[].port` | SSH 端口 | 22 |
| `hosts[].user` | SSH 用户 | root |
| `hosts[].key` | 私钥路径，支持 `~` | `~/.ssh/id_ed25519`、`~/.ssh/id_rsa` |
| `hosts[].tags` | 标签，`up <tag>` 用 | 空 |

最小示例：

```yaml
build:
  command: mvn -DskipTests package
  artifact: target/app.jar

remote:
  dir: /opt/app
  stop: sh stop.sh
  start: sh start.sh
  healthCheck:
    command: curl -fsS http://127.0.0.1:8080/actuator/health
    retries: 15
    interval: 2s

hosts:
  - name: test-1
    sshHost: oa-test     # 复用 ~/.ssh/config 的 Host oa-test
    tags: [test]
```

## 认证

优先级：**环境变量密码 → ssh-agent → 私钥**。

| 方式 | 用法 |
|---|---|
| ssh config 别名 | `hosts[].sshHost: oa-test`，自动补全 ip/user/port/identityfile |
| 私钥 | `hosts[].key: ~/.ssh/id_ed25519`，留空自动找默认私钥 |
| ssh-agent | 启动 agent 并 `ssh-add`，deploykit 自动使用（Windows 走 `\\.\pipe\openssh-ssh-agent`） |
| 密码 | 环境变量 `DEPLOYKIT_PASSWORD_<主机名大写>` 或 `DEPLOYKIT_PASSWORD` |
| 密码（Orca 插件） | 面板里可保存通用密码或按主机逐台保存，存 Orca 加密 secrets，部署时注入对应环境变量 |
| 带口令私钥 | 口令走 `DEPLOYKIT_KEY_PASSPHRASE_<主机名大写>` 或 `DEPLOYKIT_KEY_PASSPHRASE` |

主机名 `test-1` 对应 `DEPLOYKIT_PASSWORD_TEST_1`（大写，非字母数字转下划线）。

## 命令

```
deploykit init [--file deploy.yaml]
deploykit up <tag|主机名|IP>... [--dry-run] [--skip-build] [--skip-upload] [--auto-rollback] [--all]
deploykit rollback <tag|主机名|IP>... [--all]
deploykit status <tag|主机名|IP>... [--all]
deploykit hosts
deploykit targets [--json]
deploykit mcp [--workdir 目录]
deploykit install [--dry-run]
deploykit version
```

## MCP（给 AI agent 用）

在 MCP 客户端注册 stdio server：

```json
{
  "mcpServers": {
    "deploykit": {
      "command": "deploykit",
      "args": ["mcp", "--workdir", "/path/to/your/project"]
    }
  }
}
```

暴露工具：`deploy_plan`（只读）、`deploy_run`、`deploy_status`（只读）、`deploy_rollback`。

也可以安装 agent skill：`npx skills add https://github.com/515xmmxl/deploykit --skill deploy`。

## 安全

- 密码、私钥口令只从环境变量或 ssh-agent 读取，**不要写进 deploy.yaml**
- `remote.stop` / `remote.start` 会在服务器上执行任意命令，只对可信配置使用
- 存在 `~/.ssh/known_hosts` 时严格校验主机指纹
- 含内网主机信息的 `deploy.yaml` 建议加入业务项目的 `.gitignore`

## 开发

```bash
go build -o deploykit .
go test ./...
```

CI 在 Windows / macOS / Linux 三平台跑构建与测试，打 `v*` 标签由 GoReleaser 发布多平台二进制；也可以在 Actions 页面手动运行 `release` 工作流，版本号留空会自动把最新稳定版的补丁号 +1（首次为 `0.1.0`）。

## License

[MIT](LICENSE)
