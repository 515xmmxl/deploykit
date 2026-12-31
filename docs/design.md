# deploykit 设计方案与待办

> 本文档面向后续接手的人或 AI，描述项目定位、已完成实现、关键设计决策和剩余待办。
> 最后更新：2026-12-25

## 1. 项目定位

对标 Alibaba Cloud Toolkit 的 **Deploy to Host**：本地构建 → 通过 SSH/SFTP 上传产物到远端服务器 → 执行远端启停命令 → 健康检查，一条命令完成。

- 位置：`d:\projects\myapps\deploykit`（与 SpringAI 同级，**独立仓库，不依赖 SpringAI 任何代码**）
- 形态决策：**Go 单文件 CLI 为核心**，后续按需叠加：
  1. `deploykit mcp`（stdio MCP server）+ `skills/deploy/SKILL.md` —— 让 Orca 里的 agent 一句话部署
  2. Orca 插件壳（trusted-worker + 面板）—— 侧边栏配置/按钮/日志/通知，底层调用同一个 exe
  3. （可选）VS Code / IDEA 插件壳、GitHub Actions + GoReleaser 自动发布
- 为什么不做纯 Orca 插件或纯 GUI exe：
  - Orca 插件平台很新（manifest format 2、host API 1.x），绑定有演进风险；
  - 独立 CLI 可在 Orca 终端、普通终端、CI、任意 IDE 复用；
  - 纯 GUI exe 成本高且已有 ShipOwn / CtrlOps / Openship 占位。

## 2. 技术栈与环境

| 项 | 值 |
|---|---|
| 语言 | Go（`go.mod` 声明 `go 1.26.0`，便携工具链 `1.27.5` 解压在项目根 `.tools/go`） |
| 依赖 | `gopkg.in/yaml.v3`、`golang.org/x/crypto/ssh`（含 `knownhosts`、`agent`）、`github.com/pkg/sftp`、`github.com/Microsoft/go-winio`（Windows ssh-agent 命名管道） |
| 构建 | `& .\.tools\go\bin\go.exe build -o deploykit.exe .`（在项目根目录执行；本机已装全局 go 时可直接 `go build`） |
| 模块代理 | 本机 `GOPROXY=https://goproxy.io,https://goproxy.cn,direct`；goproxy.io 会卡住时改用 `$env:GOPROXY='https://goproxy.cn,direct'` |

**本机透明加密注意事项（重要）**

- 本机装有透明加密软件（按进程白名单解密），非白名单进程读到的是密文（`%TSD-Header-###%` 头）。
- 实测：`vet.exe` 读不到明文，所以 `go vet ./...` 会报 `expected 'package', found '%'`，**不是代码问题**，可忽略。
- `compile.exe` 正常；但 Trae 的沙箱内跑 `go build` 会读密文，需要在 Trae 里用非沙箱模式执行，或直接在 PowerShell / GoLand 里构建。
- 新建/修改文件统一用 Write/Edit 工具，不要用 `cp` 或重定向从旧文件复制。

**本机 Go 工具链**

- 本机没有全局 `go`，项目用便携版：下载 `go1.27.5.windows-amd64.zip` 解压到项目根 `.tools/go`，构建走 `& .\.tools\go\bin\go.exe build -o deploykit.exe .`。
- `.tools/`、`deploykit.exe` 已在 `.gitignore`，不入库；不要安装到 C 盘。

## 3. 目录结构

```
deploykit/
├── main.go                          # CLI 入口：init / up / rollback / status / hosts / mcp、参数拆分
├── go.mod / go.sum
├── .gitignore                       # 忽略 deploykit.exe、.tools、dist、deploy.yaml
├── README.md / README.en.md          # 中文/英文说明、配置参考、安全边界
├── LICENSE                          # MIT
├── .github/workflows/               # ci.yml（三平台 build+test）、release.yml（GoReleaser）
├── .goreleaser.yaml                 # 多平台二进制打包（win/linux/darwin × amd64/arm64）
├── docs/design.md                   # 本文档
├── skills/deploy/SKILL.md           # agent skill（npx skills add 安装）
├── orca-plugin/                     # Orca 插件（独立目录：仓库根含 .tools/.git 会超安装体积限制）
│   ├── orca-plugin.json             # 清单（trusted-worker + 侧边栏面板 + 状态栏）
│   ├── main.mjs                     # worker：spawn deploykit、日志回流、通知
│   └── panel.html                   # 侧边栏面板（无构建步骤，也被 VS Code 插件复用）
├── vscode-plugin/                   # VS Code 插件壳（侧边栏 WebView，复用同一 CLI 与面板）
│   ├── package.json                 # 清单（视图容器、命令、设置）
│   ├── extension.js                 # 扩展入口、WebView 桥接、状态栏
│   └── lib/                         # 任务服务、配置/二进制探测、主题与桥接注入
├── AGENTS.md                        # 给 AI 的精简说明（指向本文档）
└── internal/
    ├── config/
    │   ├── config.go                # 配置结构、Load、默认值、校验、SelectHosts
    │   ├── sshconfig.go             # ~/.ssh/config 解析（hosts[].sshHost 别名）
    │   ├── template.go              # go:embed 模板
    │   └── templates/deploy.yaml    # deploykit init 生成的模板（也是配置规格）
    ├── sshx/
    │   ├── client.go                # SSH/SFTP 封装、认证、known_hosts
    │   ├── agent_windows.go         # Windows ssh-agent 命名管道连接
    │   └── agent_unix.go            # Unix ssh-agent socket 连接
    ├── deploy/
    │   └── pipeline.go              # Build / Deploy / Up / Rollback / Status / Hosts、并发与日志
    ├── install/
    │   ├── install.go               # deploykit install：把自身目录写入用户 PATH
    │   ├── path_windows.go          # 写 HKCU\Environment 并广播 WM_SETTINGCHANGE
    │   └── path_unix.go             # 追加 shell rc（zsh/bash/profile）
    └── mcp/
        ├── server.go                # MCP stdio JSON-RPC 循环与握手
        └── tools.go                 # 4 个部署工具定义与执行
```

## 4. 配置规格（deploy.yaml）

放在**业务项目根目录**（与 pom.xml 同级），由 `deploykit init` 生成模板，字段见 [templates/deploy.yaml](../internal/config/templates/deploy.yaml)。

| 字段 | 说明 | 默认值 |
|---|---|---|
| `name` | 项目名，仅展示用 | deploy.yaml 所在目录名 |
| `build.command` | 本地构建命令，在 deploy.yaml 所在目录执行；留空跳过构建 | 空 |
| `build.artifact` | 构建产物路径（相对项目根或绝对路径），**必填** | - |
| `remote.dir` | 远端部署目录（jar 与启停脚本所在目录），**必填** | - |
| `remote.stop` | 远端停服命令，在 `remote.dir` 下执行；可为空 | 空 |
| `remote.start` | 远端启服命令，在 `remote.dir` 下执行，**必填** | - |
| `remote.healthCheck.command` | 健康检查命令，为空跳过 | 空 |
| `remote.healthCheck.retries` | 健康检查重试次数 | 10 |
| `remote.healthCheck.interval` | 重试间隔（`2s` 这类时长字符串） | 2s |
| `remote.keepReleases` | 保留最近几份备份 | 3 |
| `hosts[].name` | 主机名（唯一，用于日志前缀与选择） | 等于 ip |
| `hosts[].sshHost` | 复用 `~/.ssh/config` 的 Host 别名，补全 ip/user/port/key（显式字段优先） | 空 |
| `hosts[].ip` | 主机 IP，**必填**（用了 sshHost 可省略） | - |
| `hosts[].port` | SSH 端口 | 22 |
| `hosts[].user` | SSH 用户 | root |
| `hosts[].key` | 私钥路径，支持 `~`；不填则尝试默认私钥 | `~/.ssh/id_ed25519`、`~/.ssh/id_rsa` |
| `hosts[].tags` | 标签列表，`up <tag>` 用 | 空 |

校验规则：`build.artifact`、`remote.dir`、`remote.start`、`hosts` 非空；每个 host 必须有 `ip`；主机名不可重复。

**认证**（`internal/sshx/client.go`）

- 主机参数可来自 `~/.ssh/config`：`hosts[].sshHost` 填 Host 别名，自动补全 ip/user/port/key；deploy.yaml 显式字段优先，适合多台电脑共用一份 SSH 配置。
- 优先级：环境变量密码 > ssh-agent > 私钥。
- 密码不写进 yaml，只读环境变量：`DEPLOYKIT_PASSWORD_<主机名大写，非字母数字转下划线>` 优先，其次 `DEPLOYKIT_PASSWORD`。
- ssh-agent：读取 `SSH_AUTH_SOCK`（Unix 套接字）；Windows 未设置时默认连命名管道 `\\.\pipe\openssh-ssh-agent`（依赖 `github.com/Microsoft/go-winio`，见 `agent_windows.go` / `agent_unix.go`）。agent 不可用时静默跳过。
- 私钥：配置的 `key`；未配置时依次尝试 `~/.ssh/id_ed25519`、`~/.ssh/id_rsa`。
- 带口令的私钥：从 `DEPLOYKIT_KEY_PASSPHRASE_<主机名大写>`（优先）或 `DEPLOYKIT_KEY_PASSPHRASE` 读取口令，不交互输入。
- 主机指纹：`~/.ssh/known_hosts` 存在则严格校验（`knownhosts.New`），不存在则跳过校验（内网首次连接场景）。

## 5. CLI 规格

```
deploykit init [--file deploy.yaml]
deploykit up <tag|主机名|IP>... [--file deploy.yaml] [--skip-build] [--skip-upload] [--dry-run] [--auto-rollback] [--all]
deploykit rollback <tag|主机名|IP>... [--file deploy.yaml]
deploykit status <tag|主机名|IP>... [--file deploy.yaml]
deploykit hosts [--file deploy.yaml]
deploykit mcp [--file deploy.yaml] [--workdir 目录]
deploykit install [--dry-run]
deploykit version
```

- 目标选择：匹配 `hosts[].name`、`hosts[].ip` 或 `hosts[].tags`，多个条件取并集并去重；有未匹配的目标直接报错退出。
- `hosts`：加载全部主机并并发测试 SSH 连通性（登录后立即断开），输出每台耗时与标签，任一失败退出码 1。
- 选项可以写在位置参数后面（`up test --dry-run`），由 `main.go` 的 `splitArgs` 处理，因为标准 `flag` 包遇到第一个非选项参数就停止解析。
- 退出码：成功 0，失败 1（错误打印到 stderr，格式 `[ERROR] ...`），用法错误 2。

## 6. 部署流程（`internal/deploy/pipeline.go`）

1. **本地构建**（`deploykit up`，非 `--skip-build`/`--skip-upload`/`--dry-run`）：在 `deploy.yaml` 所在目录执行 `build.command`（Windows 用 `cmd /c`，其他用 `sh -c`），并检查产物存在。
   `--skip-upload` 不构建、不备份、不传包，只执行远端停服/启服/健康检查，适合仅调整服务器配置或启停脚本后重启。
2. **并发**：对每台目标主机起一个 goroutine（`runOnHosts`），日志加 `[主机名]` 前缀并用互斥锁保证整行输出，最后汇总失败主机。
3. **单机流程**（`deployOneHost`）：
   - 连接 SSH + SFTP；
   - `mkdir -p <dir>/.deploykit/tmp/<ts>`（`ts` 格式 `20060102-150405`）；
   - 若 `<dir>/<artifactBase>` 存在，才创建 `backups/<ts>/` 并 `cp -a` 备份旧包（没有旧版本时不留空目录；替换线上包前失败会删掉本次备份目录）；
   - SFTP 上传产物到 `tmp/<ts>/<base>`（每 10% 打印一次字节进度）；
   - 执行 `remote.stop`（失败只告警不阻断，停服脚本在进程未运行时返回非零很常见）；
   - `mv -f` 原子替换到 `<dir>/<base>`（停服后替换，避免覆盖运行中产物；上传中断不会写坏线上包）；
   - 执行 `remote.start`（失败即本机部署失败）；
   - 健康检查：重试 `retries` 次，间隔 `interval`，全部失败则本次部署失败；
   - `--auto-rollback`：`start` 或健康检查失败且本次有旧版本备份时，自动恢复该备份并重新停服/启服/健康检查，最终仍返回失败（错误信息注明已自动回滚）；无旧备份时错误信息注明无法自动回滚；
   - 清理旧备份：`ls -1t backups | tail -n +<keep+1>` 删除，保留最新 `keepReleases` 份；
   - 删除本次 `tmp/<ts>`（`defer`，失败也会清理）。
4. **回滚**（`Rollback`）：在 `backups/*/<base>` 里取最新的实际备份文件 → 先复制到临时目录，停服后 `mv` 原子恢复 → 启服/健康检查 → 删除这份已消费的备份（连续回滚会继续回退到更早版本）。
5. **状态**（`Status`）：`ls -l <dir>/<base>`、`pgrep -af <base>`（排除承载命令的远端 shell 自身）`| head -n 3`、最近 3 份备份名。
6. **dry-run**：只打印每台主机的目标地址、上传路径、备份路径、停服/启服/健康检查命令，不连接主机、不构建。

所有远端路径和参数用 `shQuote`（单引号包裹并转义 `'`）拼接，避免空格/特殊字符被 shell 解释。

## 7. MCP server（`deploykit mcp`）

零第三方依赖：stdio 上按行收发 JSON-RPC 2.0，只实现 MCP 必需方法。

- 生命周期：`initialize`（回显客户端协议版本，声明 `tools` 能力）→ `notifications/initialized`（不响应）→ `tools/list` / `tools/call`；`ping` 返回空结果。
- 错误：解析失败 `-32700`、未知方法 `-32601`、未知工具或参数非法 `-32602`；工具执行失败走结果里的 `isError: true`，具体原因写在文本里。
- 工具（`internal/mcp/tools.go`）：

| 工具 | 等价命令 | 说明 |
|---|---|---|
| `deploy_plan` | `up --dry-run` | 只读，不构建、不连接主机 |
| `deploy_run` | `up` | 可选 `skipBuild`、`autoRollback` |
| `deploy_status` | `status` | 只读 |
| `deploy_rollback` | `rollback` | 覆盖线上包并重启 |

- 参数 `hosts` 省略时作用于全部主机，兼容数组与单个字符串两种写法。
- 输出：捕获 `deploy.Options.Out` 的日志（带锁 buffer），超过 16000 字节保留首尾；失败时末尾追加 `[ERROR]` 行。
- stdout 只写协议消息，诊断信息一律写 stderr；请求串行处理，部署本身不适合并发。
- 注册方式：MCP 客户端里配置命令 `deploykit mcp --workdir <业务项目根目录>`，`deploy.yaml` 相对该目录解析。

## 8. 关键设计决策

- **兼容现有目录布局**：产物直接放 `remote.dir`，启停脚本仍在原处（对齐用户现有 `start.sh` 布局），不强制 `releases/current` 软链结构；备份/临时文件藏在 `.deploykit/` 下。
- **原子替换**：先传 tmp 再 `mv`，同分区 rename 是原子的。
- **密码只走环境变量**，不落配置文件，避免误提交。
- **不引入第三方 CLI 框架**（cobra 等），标准库 `flag` + 子命令分发，减少依赖。
- **默认跳过 `vet`**：受透明加密影响无法运行，见第 2 节。

## 9. 待办（按阶段）

### 阶段 0 收尾（CLI 打磨）

- [ ] 用真实主机联调：在业务项目（如 `xlma-auth`）执行 `deploykit init`，改好 `deploy.yaml` 与 `start.sh`/`stop.sh`，先 `up test --dry-run`，再真部署一次
- [x] `--auto-rollback`：`start` 或健康检查失败时自动恢复本次备份并重启
- [x] 上传进度输出（每 10% 打印已传/总字节）
- [x] 支持带口令私钥或 ssh-agent（ssh-agent 走 `SSH_AUTH_SOCK`，Windows 默认连 `\\.\pipe\openssh-ssh-agent`，依赖 `go-winio`；带口令私钥从 `DEPLOYKIT_KEY_PASSPHRASE_<主机名>` / `DEPLOYKIT_KEY_PASSPHRASE` 取口令）
- [x] `deploykit hosts`：列出主机并测试 SSH 连通性
- [x] 单元测试：`config.Load/SelectHosts`、`sshHost` 解析、`shQuote`、`formatBytes`、`splitArgs`、`Duration.UnmarshalYAML`
- [ ] 支持前端静态包（zip/tar 上传并解压）、多产物、Docker 镜像部署（按需，未确认）
- [ ] 支持多环境差异配置（如 prod 标签、不同 remote.dir）——目前靠 tags + 不同 hosts 实现

### 阶段 1：MCP + Skill（零插件 API 依赖）

- [x] `deploykit mcp`：stdio MCP server，工具：`deploy_plan`、`deploy_run`（`skipBuild` / `autoRollback`）、`deploy_status`、`deploy_rollback`
- [ ] 在 Orca 的 `Settings → Integrations → MCP` 注册后，agent 可直接调用上述工具
- [x] 仓库增加 `skills/deploy/SKILL.md`，可用 `npx skills add <repo> --skill deploy` 安装
- [ ] 参考：Orca MCP 文档 https://www.onorca.dev/docs/cli/skills

### 阶段 2：Orca 插件壳（体验层）

- [x] 插件骨架：`orca-plugin/orca-plugin.json`（manifest format 2，`trusted-worker` + `html` 面板 + 2 个命令 + 状态栏项 + 3 个设置：可执行文件路径、部署配置路径、默认目标），插件文件放 `orca-plugin/` 子目录；本地安装选该目录（仓库根含 `.tools`/`.git`，会被判"超过安装大小或文件数量限制"），发布时把该目录作为独立仓库根
- [x] capabilities：`workspace:read`（`workspace.list` 取工作区路径）、`notifications:show`（完成通知）、`settings:own`（可执行文件路径、配置路径与默认目标）、`secrets:own`（本机加密保存 SSH 密码）
- [x] worker（`main.mjs`）：`workspace.list` 定位本机工作区 → spawn `deploykit --file <绝对配置路径>`（未选目标时加 `--all`）→ 日志按 150ms / 50 行合批 `panels.post` → 完成后 `notifications.show` 并更新状态栏
- [x] 面板（`panel.html`，无构建步骤）：项目名/分支/路径、部署配置下拉（工作区根与一层子目录里的所有 deploy.yaml）、刷新按钮（重读配置列表并保留当前选择）、SSH 密码（通用 + 按主机逐台保存，来自 `deploykit targets --json`）、目标输入、跳过构建/跳过上传、计划/部署/状态/回滚、停止当前任务、实时日志；重新打开时用 `deploykit.state` 恢复上次日志
- [x] `deploykit up|rollback|status --all`：插件不选目标时作用于全部主机（MCP 里是同一语义）
- [ ] 在 Orca 里从文件夹安装并联调：设置 `binaryPath` 指向 `deploykit.exe`，真实主机走一次计划 → 部署
- [ ] 可选：面板直接列出 `deploy.yaml` 的主机/标签（需要 worker 解析 YAML，目前用文本输入）
- [ ] 注意：`terminal.create` 只能"在某个 workspace 里开终端并执行命令"，终端归属该 workspace 所在主机（本地/WSL/SSH），不能任意开远端主机终端；因此远端启停仍由 deploykit 自己的 SSH 完成
- [ ] 调试：`orca plugin dev watch`、`orca plugin dev emit/request`；参考 `docs/reference/plugin-authoring.md`、`examples/plugins/hello-orca`、`examples/plugins/hello-worker-panel`

**插件关键约束（实测本机 Orca 1.4.259）**

- `plugin.request` 最长等 120 秒、结果 1MiB；`panels.post` 单条 256KiB、限速 200 条/10s —— 所以部署请求立即返回 `runId`，日志与结果走事件推送。
- `workspace.readContext` 不含路径，必须用 worker 的 `workspace.list`；远端工作区（`hostId` 为 `ssh:`/`runtime:`）的路径在本机不可用，插件直接拒绝。
- `contributes.statusBarItems`（>=1.4.248）让 worker 常驻，部署不会因空闲被停；本机 Orca 1.4.259 不支持 `contributes.mcpServers`（>=1.4.276）。
- 面板保存的 SSH 密码进 Orca 加密 secrets（`secrets:own`，本机钥匙串，不跨机），部署时以 `DEPLOYKIT_PASSWORD` 注入子进程；读不到 secrets 时回落到环境变量或私钥。
- deploykit 可执行文件按「插件设置 > 插件内 `bin/` > 工作区 > PATH > 常见目录」解析，面板显示实际来源；找不到时提前告警，避免点部署才失败。

### 阶段 3（可选）

- [x] GitHub Actions + GoReleaser 多平台 Release 配置（`ci.yml` 三平台构建与测试、`release.yml` 打 `v*` 标签自动发布或 Actions 页面手动触发（版本号留空自动补丁号 +1）；Orca 插件与 VS Code 插件都产出轻量版和按平台内置 CLI 的包——后者解压或安装即用，不依赖 PATH）
- [x] deploykit 可执行文件按「插件设置 > 插件内 `bin/` > 工作区 > PATH > 常见安装目录」解析，面板显示实际来源；找不到时提前告警
- [x] `go.mod` module 改为 `github.com/515xmmxl/deploykit` 并同步内部 import
- [ ] 推 GitHub 仓库并打 `v0.1.0` 标签完成首次发布
- [x] VS Code 插件壳（`vscode-plugin/`，侧边栏 WebView 复用 `orca-plugin/panel.html`，本机 SecretStorage 保存密码）
- [ ] IDEA 插件壳（复用同一 CLI）
- [ ] Orca automation 定时部署 / CI 集成

## 10. 调研参考

- Orca 插件平台文档：https://www.greptile.com/grepository/stablyai/orca/docs/plugin-platform
- Orca 插件作者指南：https://github.com/stablyai/orca/blob/main/docs/reference/plugin-authoring.md
- Orca 插件能力表：https://github.com/stablyai/orca/blob/main/src/shared/plugins/capabilities/plugin-capabilities.ts
- Orca 插件终端 Host API：https://github.com/stablyai/orca/blob/main/src/shared/plugins/workers/plugin-host-api-terminal-methods.ts
- Orca 运行方式：https://www.onorca.dev/docs/ways-to-run
- Alibaba Cloud Toolkit（对标）：https://help.aliyun.com/document_detail/108590.html
- 同类产品：DeployMate / SSH Deploy / Maven Deploy（JetBrains 插件）、ShipOwn（桌面端）、Openship（自托管平台）、Tow（Go CLI + MCP）、dsh-server-deploy（插件式部署流水线）
