# deploykit

> One command to deploy a locally built artifact to remote Linux hosts over SSH: build → upload → backup → stop → start → health check.

A standalone single-binary CLI in the spirit of Alibaba Cloud Toolkit's *Deploy to Host* — no IDE plugin, no agent on the server, no Python/Java runtime required. Runs on Windows / macOS / Linux; the target only needs SSH.

English | [中文](README.md)

For a guide to choosing release assets and using the CLI, MCP server, skill and Orca plugin, see [Download & usage guide](docs/usage.md) (Chinese).

## Features

- **One command**: `deploykit up test`
- **Atomic replace**: upload to a temp dir, then `mv`, so a broken upload never corrupts the running artifact
- **Backups and rollback**: keeps previous releases; `rollback` reverts, `--auto-rollback` restores on failed start or health check
- **Dry run**: `up --dry-run` prints the plan without touching any host
- **Parallel hosts**: select by tag / name / IP and run concurrently
- **No credentials on disk**: passwords come from env vars; keys reuse `~/.ssh/config` or ssh-agent
- **MCP server**: `deploykit mcp` exposes deploy tools to AI agents
- **Optional Orca plugin**: sidebar panel, live logs, desktop notifications — install the cloned `orca-plugin/` folder from Orca. The plugin finds `deploykit` automatically when it is on `PATH` or in the project root

## Install

Download the archive for your platform from [Releases](../../releases/latest), unzip it and run once:

```bash
./deploykit install     # adds its own directory to the user PATH (HKCU on Windows, shell rc on Unix)
```

Open a new terminal and you are ready; adding `deploykit` to `PATH` manually works too.

Or install with Go (1.26+):

```bash
go install github.com/515xmmxl/deploykit@latest
```

Build from source:

```bash
git clone https://github.com/515xmmxl/deploykit.git
cd deploykit
go build -o deploykit .
./deploykit help
```

**Orca plugin (optional)**: download a plugin archive from [Releases](../../releases/latest), unzip it, then Orca → Settings → Plugins → Install from folder and pick the unzipped folder. Two flavours:

- `deploykit-orca-plugin_<version>_<os>_<arch>.zip`: bundles the matching CLI, works out of the box (no PATH, no setup)
- `deploykit-orca-plugin_<version>.zip`: light version with scripts only, needs deploykit on `PATH` or configured in plugin settings

## Quick start

In the root of the project you want to deploy:

```bash
deploykit init                # writes a deploy.yaml template
# edit hosts, remote.dir, stop/start commands
deploykit hosts               # test SSH connectivity
deploykit up test --dry-run   # review the plan
deploykit up test             # deploy
```

## Configuration (deploy.yaml)

| Field | Description | Default |
|---|---|---|
| `name` | Display name | directory name |
| `build.command` | Local build command, run in the config directory; empty skips | empty |
| `build.artifact` | Artifact path (relative or absolute), **required** | - |
| `remote.dir` | Remote deployment directory, **required** | - |
| `remote.stop` | Remote stop command, run in `remote.dir` | empty |
| `remote.start` | Remote start command, **required** | - |
| `remote.healthCheck.command` | Health check command; empty skips | empty |
| `remote.healthCheck.retries` | Retries | 10 |
| `remote.healthCheck.interval` | Interval (`2s`) | 2s |
| `remote.keepReleases` | Backups to keep | 3 |
| `hosts[].name` | Host name for logs and selection | `ip` |
| `hosts[].sshHost` | Reuse a `~/.ssh/config` Host alias | empty |
| `hosts[].ip` | Host address (optional with `sshHost`) | - |
| `hosts[].port` | SSH port | 22 |
| `hosts[].user` | SSH user | root |
| `hosts[].key` | Private key path (`~` supported) | `~/.ssh/id_ed25519`, `~/.ssh/id_rsa` |
| `hosts[].tags` | Tags for `up <tag>` | empty |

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

hosts:
  - name: test-1
    sshHost: oa-test     # Host alias from ~/.ssh/config
    tags: [test]
```

## Authentication

Order: **password env var → ssh-agent → private key**.

| Method | Usage |
|---|---|
| ssh config alias | `hosts[].sshHost: oa-test` fills ip/user/port/identity file |
| Private key | `hosts[].key`, or leave empty to use default keys |
| ssh-agent | Start the agent and `ssh-add`; picked up automatically |
| Password | `DEPLOYKIT_PASSWORD_<HOSTNAME_UPPER>` or `DEPLOYKIT_PASSWORD` |
| Key passphrase | `DEPLOYKIT_KEY_PASSPHRASE_<HOSTNAME_UPPER>` or `DEPLOYKIT_KEY_PASSPHRASE` |

`test-1` maps to `DEPLOYKIT_PASSWORD_TEST_1` (uppercase, non-alphanumerics become underscores).

## Commands

```
deploykit init [--file deploy.yaml]
deploykit up <tag|name|ip>... [--dry-run] [--skip-build] [--skip-upload] [--auto-rollback] [--all]
deploykit rollback <tag|name|ip>... [--all]
deploykit status <tag|name|ip>... [--all]
deploykit hosts
deploykit mcp [--workdir dir]
deploykit install [--dry-run]
deploykit version
```

## MCP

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

Tools: `deploy_plan` (read-only), `deploy_run`, `deploy_status` (read-only), `deploy_rollback`.

Install the agent skill with `npx skills add https://github.com/515xmmxl/deploykit --skill deploy`.

## Security

- Passwords and key passphrases are read from env vars or ssh-agent only — never put them in `deploy.yaml`
- `remote.stop` / `remote.start` run arbitrary commands on the server; only use trusted configs
- Host keys are strictly verified when `~/.ssh/known_hosts` exists
- Add `deploy.yaml` to your project's `.gitignore` if it contains internal host details

## Development

```bash
go build -o deploykit .
go test ./...
```

CI builds and tests on Windows, macOS and Linux; pushing a `v*` tag publishes multi-platform binaries with GoReleaser. You can also run the `release` workflow manually from the Actions page: leave the version input empty to bump the latest stable release's patch version by 1 (the first release is `0.1.0`).

## License

[MIT](LICENSE)
