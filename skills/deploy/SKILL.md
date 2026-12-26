---
name: deploy
description: 通过 deploykit 把本地构建产物部署到远程 Linux 主机（SSH + SFTP）。当用户要求部署、上线、发布、重启远端服务、回滚版本或查看远端部署状态时使用。
---

# deploykit 部署

`deploykit` 是业务项目根目录下的一个 CLI（与 `deploy.yaml` 同级执行）。它把「本地构建 → 上传 → 备份 → 停服 → 启服 → 健康检查」收敛成一条命令。

## 何时使用

- 用户说「部署到测试/生产」「上线」「发布」「回滚」「看看服务器上的包/进程」。
- 项目根目录存在 `deploy.yaml`；没有时先 `deploykit init` 再补全配置，不要凭空猜测主机信息。

## 标准流程

1. **确认配置**：读项目根目录的 `deploy.yaml`，确认 `hosts`、`remote.dir`、启停命令、健康检查。配置文件包含真实主机信息，不要提交到 Git。
2. **先出计划**：`deploykit up <tag> --dry-run`，把目标主机、上传路径、启停命令展示给用户确认。
3. **再执行部署**：`deploykit up <tag>`；产物已构建好时可加 `--skip-build`，需要兜底时加 `--auto-rollback`（启服或健康检查失败会自动恢复本次备份）。
4. **失败处理**：先看输出里失败的是哪台主机、哪一步（上传 / 停服 / 启服 / 健康检查）。部署失败但服务仍可用时，用 `deploykit rollback <tag>` 回退；再向用户报告原因，不要反复重试。
5. **事后核对**：`deploykit status <tag>` 查看产物时间、进程与最近备份。

## 命令速查

```
deploykit init                                  生成 deploy.yaml 模板
deploykit hosts                                 列出全部主机并测试 SSH 连通性
deploykit up <tag|主机名|IP>... [--dry-run] [--skip-build] [--auto-rollback]
deploykit rollback <tag|主机名|IP>...
deploykit status <tag|主机名|IP>...
deploykit mcp                                   以 MCP stdio server 运行
```

目标参数匹配 `hosts[].tags`、`hosts[].name` 或 `hosts[].ip`，多个条件取并集。

## MCP 工具

在 MCP 客户端注册 `deploykit mcp --workdir <项目根目录>` 后，可直接调用：

| 工具 | 作用 |
|---|---|
| `deploy_plan` | 等价 `up --dry-run`，只读 |
| `deploy_run` | 构建并部署（`skipBuild` / `autoRollback` 可选） |
| `deploy_status` | 查看远端产物、进程与备份，只读 |
| `deploy_rollback` | 回滚到最近一份备份并重启 |

## 安全边界

- 密码只从环境变量读取：`DEPLOYKIT_PASSWORD_<主机名大写>` 或 `DEPLOYKIT_PASSWORD`；带口令私钥用 `DEPLOYKIT_KEY_PASSPHRASE_*`。不要把密码写进 `deploy.yaml`、命令历史或对话里。
- `deploy_run` 和 `deploy_rollback` 会改动远端线上文件并重启服务；执行前必须让用户确认目标主机与环境。
- `deploy_plan`、`deploy_status` 是只读操作，可放心先跑。
