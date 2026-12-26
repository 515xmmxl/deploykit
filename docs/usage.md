# deploykit 下载与使用指南

> 适用所有 `vX.Y.Z` Release。文中以 `v0.1.0` 为例，下载时请把文件名里的 `0.1.0` 替换为实际版本号。
> 发布页：<https://github.com/515xmmxl/deploykit/releases/latest>

## 目录

1. [我该下载哪个文件](#1-我该下载哪个文件)
2. [系统与架构对照](#2-系统与架构对照)
3. [校验下载文件](#3-校验下载文件)
4. [CLI 使用](#4-cli-使用)
5. [Orca 插件使用](#5-orca-插件使用)
6. [MCP 使用](#6-mcp-使用)
7. [Skill（agent 技能）使用](#7-skillagent-技能使用)
8. [升级与覆盖安装](#8-升级与覆盖安装)
9. [常见问题](#9-常见问题)

## 1. 我该下载哪个文件

| 使用方式 | 下载文件 | 说明 |
|---|---|---|
| **CLI（命令行）** | `deploykit_<版本>_<系统>_<架构>.zip`（Windows/macOS）或 `.tar.gz`（Linux） | 单文件可执行程序，解压即用 |
| **MCP** | 与 CLI 相同，无需额外文件 | 用同一个 `deploykit` 可执行程序以 `deploykit mcp` 启动 |
| **Skill（agent 技能）** | 无需下载额外程序；技能文件在仓库 `skills/deploy/SKILL.md` | 底层仍需要本机有 CLI（或已注册 MCP） |
| **Orca 插件（推荐）** | `deploykit-orca-plugin_<版本>_<系统>_<架构>.zip` | 插件包内已附带同版本 CLI，解压即用 |
| **Orca 插件（轻量版）** | `deploykit-orca-plugin_<版本>.zip` | 只含插件脚本，需本机已安装 CLI 并在 PATH 或插件设置中指定路径 |
| **校验文件** | `checksums.txt` | 各产物的 SHA256，用于校验下载文件 |
| **源码** | `Source code (zip/tar.gz)` | 仅用于阅读源码或自行构建，普通使用不需要 |

## 2. 系统与架构对照

先确认系统与架构：

- Windows：PowerShell 执行 `$env:PROCESSOR_ARCHITECTURE`（`AMD64` / `ARM64`）
- macOS / Linux：执行 `uname -m`（`x86_64` 对应 `amd64`，`aarch64` / `arm64` 对应 `arm64`）

| 系统 | 架构 | CLI 文件 | Orca 内置 CLI 插件 |
|---|---|---|---|
| Windows | x86_64 | `deploykit_<版本>_windows_amd64.zip` | `deploykit-orca-plugin_<版本>_windows_amd64.zip` |
| Windows | ARM64 | `deploykit_<版本>_windows_arm64.zip` | 无内置版，改用轻量插件 + 上面的 CLI |
| macOS | Intel | `deploykit_<版本>_darwin_amd64.zip` | `deploykit-orca-plugin_<版本>_darwin_amd64.zip` |
| macOS | Apple Silicon | `deploykit_<版本>_darwin_arm64.zip` | `deploykit-orca-plugin_<版本>_darwin_arm64.zip` |
| Linux | x86_64 | `deploykit_<版本>_linux_amd64.tar.gz` | `deploykit-orca-plugin_<版本>_linux_amd64.zip` |
| Linux | ARM64 | `deploykit_<版本>_linux_arm64.tar.gz` | `deploykit-orca-plugin_<版本>_linux_arm64.zip` |

> 以 `v0.1.0` 为例，Windows x64 的 CLI 文件就是 `deploykit_0.1.0_windows_amd64.zip`。
> 架构选错时，Windows 会提示“此应用无法在你的电脑上运行”，macOS 会提示“无法打开”或架构不兼容。

## 3. 校验下载文件

对照 `checksums.txt` 中对应文件那一行的 SHA256（下面以 `0.1.0` 为例）：

```powershell
# Windows PowerShell
Get-FileHash .\deploykit_0.1.0_windows_amd64.zip -Algorithm SHA256
```

```bash
# Linux
sha256sum deploykit_0.1.0_linux_amd64.tar.gz

# macOS
shasum -a 256 deploykit_0.1.0_darwin_arm64.zip
```

Linux 下如果所有产物都放在同一目录，也可以直接 `sha256sum -c checksums.txt --ignore-missing`。

## 4. CLI 使用

### 4.1 安装

**Windows**

1. 解压 `deploykit_<版本>_windows_amd64.zip`，把 `deploykit.exe` 放到一个固定目录，例如 `%LOCALAPPDATA%\Programs\deploykit\`（插件会自动识别该目录）。
2. 在该目录打开终端执行：

```powershell
.\deploykit.exe install
```

3. 重新打开终端，执行 `deploykit version` 确认生效。

**macOS / Linux**

```bash
# macOS 用 unzip；Linux 用 tar -xzf
unzip deploykit_0.1.0_darwin_arm64.zip
# tar -xzf deploykit_0.1.0_linux_amd64.tar.gz

chmod +x deploykit
./deploykit install        # 把所在目录加入 shell 启动文件；--dry-run 可先预览
```

`install` 会修改用户 PATH（Windows 写注册表 `HKCU\Environment`，Unix 追加 zsh/bash/profile 启动文件），重新打开终端后可用。也可以手动把 `deploykit` 放到 PATH 或放到项目根目录。

> 如果想把程序放在 `~/bin` 或 `/usr/local/bin` 等标准位置，先在目标目录执行 `./deploykit install` 再加入 PATH，后续升级和插件查找都更稳定。
>
> macOS 从浏览器下载后若被系统拦截，可执行 `xattr -d com.apple.quarantine ./deploykit`；Windows SmartScreen 提示时选择“更多信息 → 仍要运行”（二进制未签名）。

### 4.2 部署项目

在业务项目根目录（`deploy.yaml` 会和 `pom.xml` / `package.json` 同级）：

```bash
deploykit init                       # 生成 deploy.yaml 模板
# 编辑 deploy.yaml：hosts、build.command/artifact、remote.dir、start/stop、healthCheck 等
deploykit hosts                      # 并发测试所有主机 SSH 连通性
deploykit up test --dry-run          # 只看部署计划，不构建、不连接主机
deploykit up test                    # 真正构建并部署（test 可以是标签、主机名或 IP）
deploykit status test                # 查看远端产物、进程与最近备份
deploykit rollback test              # 回滚到最近一次备份并重启
```

常用选项：

- `up` 支持 `--skip-build`（跳过本地构建）、`--skip-upload`（不传包，只重启远端现有包）、`--auto-rollback`（启服或健康检查失败自动回滚）、`--all`（作用于全部主机，不指定目标时使用）。
- `rollback` / `status` 支持 `--all`；所有命令支持 `--file` 指定非默认配置文件。
- 目标参数匹配 `hosts[].tags`、`hosts[].name`、`hosts[].ip`，多个目标取并集并去重。
- `deploykit targets [--json]` 可只读列出配置里的主机，供脚本或插件读取。

### 4.3 deploy.yaml 最小示例

```yaml
name: demo

build:
  command: mvn clean package -DskipTests   # 留空表示跳过本地构建
  artifact: target/demo.jar

remote:
  dir: /opt/app                            # 远端部署目录，jar 与启停脚本所在目录
  stop: sh stop.sh                         # 可为空
  start: sh start.sh
  healthCheck:
    command: curl -fsS http://127.0.0.1:8080/actuator/health
    retries: 10
    interval: 2s
  keepReleases: 3

hosts:
  - name: test-1
    sshHost: oa-test        # 复用 ~/.ssh/config 的 Host 别名；也可直接写 ip/port/user/key
    # ip: 10.0.0.11
    # port: 22
    # user: root
    # key: ~/.ssh/id_rsa
    tags: [test]
```

| 字段 | 说明 | 默认值 |
|---|---|---|
| `build.command` | 本地构建命令，在 `deploy.yaml` 所在目录执行；留空跳过 | 空 |
| `build.artifact` | 构建产物路径（相对项目根或绝对路径），**必填** | - |
| `remote.dir` | 远端部署目录，**必填** | - |
| `remote.stop` | 远端停服命令，在 `remote.dir` 下执行；失败只告警 | 空 |
| `remote.start` | 远端启服命令，在 `remote.dir` 下执行，**必填** | - |
| `remote.healthCheck` | 健康检查命令、重试次数与间隔；`command` 为空跳过 | `retries=10`，`interval=2s` |
| `remote.keepReleases` | 保留最近几份备份供回滚 | `3` |
| `hosts` | 目标主机列表，**必填**；每项至少通过 `ip` 或 `sshHost` 指定地址 | - |
| `hosts[].name/port/user/key/tags` | 主机名（默认等于 ip）、端口（`22`）、用户（`root`）、私钥、标签 | 见左 |

密码与私钥口令只从环境变量读取，不要写进 `deploy.yaml`：

```powershell
# Windows PowerShell 示例：主机 test-1 对应环境变量后缀 TEST_1
$env:DEPLOYKIT_PASSWORD_TEST_1 = "your-password"
```

```bash
# macOS / Linux 示例
export DEPLOYKIT_PASSWORD_TEST_1='your-password'
```

- 主机专属变量 `DEPLOYKIT_PASSWORD_<主机名大写，非字母数字转下划线>` 优先，其次通用变量 `DEPLOYKIT_PASSWORD`。
- 认证优先级：环境变量密码 > ssh-agent > 私钥（`hosts[].key`，或 `~/.ssh/id_ed25519`、`~/.ssh/id_rsa`）；`sshHost` 可复用 `~/.ssh/config` 的 Host 别名。
- 带口令的私钥使用 `DEPLOYKIT_KEY_PASSPHRASE_<主机名大写>` 或 `DEPLOYKIT_KEY_PASSPHRASE`。
- `deploy.yaml` 含真实主机信息，建议加入业务项目的 `.gitignore`，不要提交到公开仓库。

## 5. Orca 插件使用

1. 下载对应系统的插件包：`deploykit-orca-plugin_<版本>_<系统>_<架构>.zip`（推荐，已内置 CLI）。
2. 解压到一个独立目录，确保目录根下能直接看到 `orca-plugin.json`、`main.mjs`、`panel.html`（以及内置版 `bin/`）。
3. 打开 Orca → **Settings → Plugins → Install from folder**，选择该目录。
4. 在 Orca 中打开一个**本地工作区**（远端工作区不支持），项目根或一层子目录里需要有 `deploy.yaml`；没有时先在项目根执行 `deploykit init` 并补齐配置。
5. 打开侧边栏 **DeployKit** 面板：
   - 顶部选择部署配置（多模块仓库会列出根及一层子目录里的 `deploy.yaml`，下拉显示相对路径，悬停可看完整路径）；
   - SSH 密码区保存通用密码，或按主机单独保存（存到 Orca 本机加密 secrets），输入框留空点「保存」不会误删密码，删除请点「清除」；
   - 目标输入默认预填插件设置里的默认部署目标，留空表示全部主机；
   - 依次可用「查看计划」「部署」「查看状态」「回滚」「停止当前任务」，日志实时显示；
   - 右上角「使用说明」可打开面板内置的精简手册（离线可看，含最小配置示例），其中的「查看完整在线文档」会通过系统浏览器打开本文档。

说明：

- 插件要求 Orca `>= 1.4.248`；插件设置项包括可执行文件路径（`binaryPath`）、默认部署配置（`configPath`）、默认部署目标（`targets`）。
- 使用内置 CLI 版时无需安装 CLI；如果设置了 `binaryPath`，会优先使用设置里的路径。
- 轻量版 `deploykit-orca-plugin_<版本>.zip` 需要先按第 4 节安装 CLI，或在插件设置里填写 `deploykit.exe` 完整路径。
- Windows ARM64 没有内置 CLI 的插件包：使用轻量版插件 + `deploykit_<版本>_windows_arm64.zip`，并在插件设置里指定可执行文件路径。

## 6. MCP 使用

MCP 没有单独产物，使用 CLI 可执行程序即可（推荐先按第 4 节安装 CLI）。在支持 MCP 的客户端中注册 stdio server：

```json
{
  "mcpServers": {
    "deploykit": {
      "command": "deploykit",
      "args": ["mcp", "--workdir", "/path/to/your/project"],
      "env": {
        "DEPLOYKIT_PASSWORD_TEST_1": "your-password"
      }
    }
  }
}
```

Windows 示例（路径可以用正斜杠，或把 `command` 写成 `deploykit.exe` 的绝对路径）：

```json
{
  "mcpServers": {
    "deploykit": {
      "command": "C:/Tools/deploykit/deploykit.exe",
      "args": ["mcp", "--workdir", "D:/projects/myapp"]
    }
  }
}
```

- `--workdir` 指向包含 `deploy.yaml` 的业务项目根目录；不指定时按启动进程的当前目录找 `deploy.yaml`，也可以用 `--file` 指定配置。
- 如果只安装了内置 CLI 的 Orca 插件、没有单独安装 CLI，也可以把插件目录下 `bin/deploykit.exe`（macOS/Linux 为 `bin/deploykit`）的绝对路径填到 `command`。
- 密码建议用系统环境变量或客户端的 env 配置注入；不要把真实密码提交到仓库里的配置文件。
- 注册后可用的工具：

| 工具 | 作用 | 是否改动远端 |
|---|---|---|
| `deploy_plan` | 打印部署计划（等价 `up --dry-run`） | 否 |
| `deploy_run` | 构建并部署（可选 `skipBuild`、`autoRollback`） | 是 |
| `deploy_status` | 查看远端产物、进程与备份 | 否 |
| `deploy_rollback` | 回滚到最近一次备份并重启 | 是 |

- 工具参数 `hosts` 可传标签、主机名或 IP（数组或单个字符串），省略时作用于配置里的全部主机。建议让 agent 先跑 `deploy_plan` / `deploy_status`，确认后再执行 `deploy_run` / `deploy_rollback`。
- 若客户端不支持 `env`，请把 `DEPLOYKIT_PASSWORD_*` 配置在系统或客户端进程环境里；私钥/agent 方式同样可用。

## 7. Skill（agent 技能）使用

Skill 不是可执行文件，作用是告诉 AI agent 何时以及如何调用 deploykit。安装方式任选其一：

```bash
# 方式一：从 GitHub 仓库安装
npx skills add https://github.com/515xmmxl/deploykit --skill deploy
```

方式二：从 Release 的 `Source code (zip/tar.gz)` 或仓库里取出 [`skills/deploy/SKILL.md`](https://github.com/515xmmxl/deploykit/blob/main/skills/deploy/SKILL.md)，按所用 agent 客户端的技能目录要求放入（例如 Orca / Claude Code 等支持 skills 的目录）。

使用前提：

- 本机已按第 4 节安装 CLI 并加入 PATH；或在 MCP 客户端注册了第 6 节的 `deploykit` MCP。
- 业务项目根目录有 `deploy.yaml`。

安装后可以直接对 agent 说“部署到 test”“看下线上状态”“回滚到上一版”；skill 要求 agent 先读配置、先执行 `up ... --dry-run` 并把目标主机和命令给用户确认，再执行部署或回滚。

## 8. 升级与覆盖安装

- **CLI**：下载新版本压缩包，关闭正在使用 `deploykit` 的终端后覆盖原安装目录里的可执行文件，执行 `deploykit version` 确认版本。所在目录已在 PATH 中时无需再次 `install`。
- **Orca 插件**：下载新版插件包，解压覆盖原插件目录（或安装到新目录后在 Settings → Plugins 中移除旧版），确保内置版 `bin/` 目录来自新包；插件重新加载后即使用新版 CLI。
- **MCP**：跟随 CLI 更新，客户端配置无需改动。
- **Skill**：重新执行 `npx skills add https://github.com/515xmmxl/deploykit --skill deploy`，或替换对应的 `SKILL.md`。

## 9. 常见问题

- **`deploykit` 命令找不到**：重新打开终端；Orca 需要完全退出（含托盘）再启动才能读到新 PATH；或把可执行文件放到项目根目录 / 在插件设置里填写完整路径。
- **Orca 面板提示「缺少配置」**：在项目根目录执行 `deploykit init` 生成 `deploy.yaml` 并填入 `hosts`、`remote.dir`、`remote.start` 等必填项后点「重新检测」。
- **Orca 面板提示「配置读取失败」**：按面板给出的具体错误检查 `deploy.yaml` 格式/必填字段，并确认插件使用的 deploykit 可执行文件存在且能运行（可在终端执行 `deploykit targets --json` 验证）。
- **MCP 客户端连接不上或工具无响应**：确认 `command` 指向的二进制可执行（绝对路径最稳），`args` 中 `--workdir` 是包含 `deploy.yaml` 的项目目录；不要把 `deploykit mcp` 包在会额外输出日志的 shell 脚本里。
- **第一次部署失败并提示没有旧备份无法自动回滚**：首次部署不存在旧版本，`--auto-rollback` 没有可恢复的备份，属于正常提示；请直接检查本次启服/健康检查错误。
- **想回退多步**：`rollback` 每次会消费掉最近一份备份，重复执行会继续回退到更早版本。

更多配置与设计说明见 [README.md](https://github.com/515xmmxl/deploykit/blob/main/README.md) 与 [docs/design.md](https://github.com/515xmmxl/deploykit/blob/main/docs/design.md)。
