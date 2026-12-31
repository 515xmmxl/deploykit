// 配置扫描、目标解析与并发互斥键：规则与 orca-plugin/main.mjs 保持一致
const { existsSync, readdirSync } = require('node:fs')
const { basename, dirname, isAbsolute, join } = require('node:path')
const { platform } = require('node:process')

/** 扫描工作区根与一层子目录里的 deploy.yaml；不深入多层，避免在 target/node_modules 里乱找。 */
function scanConfigs(workspacePath) {
  const found = []
  const root = join(workspacePath, 'deploy.yaml')
  if (existsSync(root)) {
    found.push(root)
  }
  try {
    const dirs = readdirSync(workspacePath, { withFileTypes: true })
      .filter((entry) => entry.isDirectory() && !entry.name.startsWith('.') && entry.name !== 'node_modules' && entry.name !== 'target')
      .map((entry) => entry.name)
      .sort()
    for (const name of dirs) {
      const candidate = join(workspacePath, name, 'deploy.yaml')
      if (existsSync(candidate)) {
        found.push(candidate)
      }
    }
  } catch {
    // 目录不可读时只保留已找到的项
  }
  return found
}

/** 部署配置路径，优先级：面板选择 > 设置 > 工作区根 > 排序后的第一个子目录配置。 */
function resolveConfigPath(workspacePath, requested, settingConfigPath, configs) {
  for (const value of [requested, settingConfigPath]) {
    const raw = String(value ?? '').trim()
    if (raw === '') {
      continue
    }
    const candidate = isAbsolute(raw) ? raw : join(workspacePath, raw)
    if (existsSync(candidate)) {
      return candidate
    }
  }
  const root = join(workspacePath, 'deploy.yaml')
  if (existsSync(root)) {
    return root
  }
  return configs.length > 0 ? configs[0] : root
}

/** 目标可以每行一个，也允许逗号分隔；顺带去掉空项和重复。 */
function parseTargets(value) {
  if (typeof value !== 'string' || value.trim() === '') {
    return []
  }
  const seen = new Set()
  const targets = []
  for (const part of value.split(/[\n,]/)) {
    const target = part.trim()
    if (target !== '' && !seen.has(target)) {
      seen.add(target)
      targets.push(target)
    }
  }
  return targets
}

/** 面板传空串表示用户明确选择全部主机，只有命令入口未传时才回退设置。 */
function resolveRunTargets(inputTargets, settingsTargets) {
  const raw = inputTargets === undefined || inputTargets === null ? settingsTargets : inputTargets
  return parseTargets(raw)
}

/** 与 deploykit 的 SelectHosts 一致：目标为空表示全部，否则匹配 name/ip/tags。 */
function matchTargets(hosts, targets) {
  if (!Array.isArray(targets) || targets.length === 0) {
    return hosts
  }
  return hosts.filter((host) => targets.some((target) =>
    host.name === target || host.ip === target || (Array.isArray(host.tags) && host.tags.includes(target))))
}

/** 主机名转环境变量后缀：大写，非字母数字变下划线（与 deploykit 一致）。 */
function envSuffix(hostName) {
  return String(hostName).toUpperCase().replace(/[^A-Z0-9]/g, '_')
}

function buildArgs(command, targets, input) {
  const args = command === 'plan' ? ['up'] : [command]
  args.push(...targets)
  if (targets.length === 0) {
    args.push('--all')
  }
  if (command === 'plan') {
    args.push('--dry-run', '--skip-build')
  }
  if (command === 'up') {
    if (input && input.skipBuild === true) {
      args.push('--skip-build')
    }
    if (input && input.skipUpload === true) {
      args.push('--skip-upload')
    }
    if (input && input.autoRollback === true) {
      args.push('--auto-rollback')
    }
  }
  return args
}

/** 本机路径归一化：统一分隔符，Windows 下忽略大小写，避免同一配置因写法不同绕过互斥。 */
function normalizeLocalPath(value) {
  const normalized = String(value ?? '').replace(/\\/g, '/').replace(/\/+$/, '')
  return platform === 'win32' ? normalized.toLowerCase() : normalized
}

/** 远端目录归一化：去掉首尾空白、压缩重复斜杠并去掉末尾斜杠。 */
function normalizeRemoteDir(value) {
  const raw = String(value ?? '').trim().replace(/\/+/g, '/')
  if (raw === '') {
    return ''
  }
  return raw.length > 1 ? raw.replace(/\/+$/, '') : raw
}

/** 主机身份优先用 ip:port，避免不同 SSH 别名指向同一台机器时无法识别冲突。 */
function hostIdentity(host) {
  const address = String((host && host.ip) || (host && host.name) || '').toLowerCase()
  return `${address}:${(host && host.port) || 22}`
}

/** 生成互斥锁键：同一配置一把锁；跨配置按选中的每台主机+部署目录加锁。 */
function buildLockKeys(input) {
  const configPath = String((input && input.configPath) || '')
  const keys = [`config:${normalizeLocalPath(configPath)}`]
  const listing = input && input.listing
  if (!listing || listing.unsupported) {
    // 旧版 CLI 无法解析目标主机，只能退回全局互斥，避免跨项目并发改同一台主机
    keys.push('global:*')
    return keys
  }
  const hosts = matchTargets(listing.hosts, input && input.targets)
  if (hosts.length === 0) {
    return keys
  }
  const dir = normalizeRemoteDir(listing.remoteDir)
  for (const host of hosts) {
    const identity = hostIdentity(host)
    if (dir === '') {
      keys.push(`host:${identity}`)
    } else {
      keys.push(`hostdir:${identity}|${dir}`)
    }
  }
  return keys
}

/** 面板/通知里展示的任务名：根配置用工作区目录名，子目录配置用模块目录名。 */
function taskLabel(workspacePath, configPath) {
  const configDir = dirname(configPath)
  if (normalizeLocalPath(configDir) === normalizeLocalPath(workspacePath)) {
    return basename(workspacePath)
  }
  return basename(configDir) || basename(workspacePath)
}

function describeTargets(targets) {
  return targets.length > 0 ? targets.join(', ') : '全部主机'
}

module.exports = {
  scanConfigs,
  resolveConfigPath,
  parseTargets,
  resolveRunTargets,
  matchTargets,
  envSuffix,
  buildArgs,
  normalizeLocalPath,
  normalizeRemoteDir,
  buildLockKeys,
  taskLabel,
  describeTargets
}
