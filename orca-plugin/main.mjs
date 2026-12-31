// DeployKit 的 Orca 插件 worker：在桌面机上以当前用户身份运行，
// 读工作区里的 deploy.yaml，spawn deploykit 子进程，并把日志推给侧边栏面板。
//
// 为什么 run 类请求立即返回：Orca 的 plugin.request 最长只等 120s，
// 而构建 + 上传 + 健康检查经常更久，所以这里只回报 runId，
// 后续日志与结果走 orca.panels.post，面板用事件接收。
import { spawn } from 'node:child_process'
import { existsSync, readdirSync } from 'node:fs'
import { homedir } from 'node:os'
import { basename, dirname, isAbsolute, join } from 'node:path'
import { fileURLToPath } from 'node:url'

// 插件自身目录：内置版会把同版本 CLI 放在 bin/ 下
const pluginRoot = dirname(fileURLToPath(import.meta.url))

// 日志只留最近一段，避免长时间运行把内存撑大；面板同理。
const LOG_LIMIT = 200_000
const MAX_LINE_CHARS = 4000
// panels.post 限速 200 条 / 10s、单条 256KiB，合批发送既稳又快
const FLUSH_INTERVAL_MS = 150
const MAX_BATCH_LINES = 50

const COMMANDS = new Set(['plan', 'up', 'status', 'rollback'])

// 面板里保存的 SSH 密码在 Orca 加密 secrets 中的键名
const SECRET_KEY = 'sshPassword'

// 同时运行的任务上限：避免多个构建同时抢满本机资源，也控制日志推送量
const MAX_PARALLEL_TASKS = 3
// 每个工作区/配置都会保留最近一次任务状态，超过总数时清理最早的已完成任务
const MAX_RETAINED_TASKS = 16

// 任务表：按 runId 存运行中与最近完成的任务，状态、日志、取消、互斥都按任务隔离
const tasks = new Map()
let nextRunId = 0

/** @type {import('orca/worker').Activate} */
export default async function activate(orca) {
  orca.panels.handle('deploykit.info', async (input) => {
    const workspace = await resolveWorkspace(orca, input)
    const binary = await resolveBinary(orca, workspace)
    // 一次列出工作区里所有可部署配置（根 + 一层子目录），面板据此给出下拉选择
    const configs = scanConfigs(workspace.path)
    const configPath = await resolveConfigPath(orca, workspace, null, configs)
    // workspace.name 在 Orca 里常常是分支名，优先用仓库名，其次目录名
    const projectName = typeof workspace.project === 'string' && workspace.project !== ''
      ? workspace.project
      : basename(workspace.path)
    const defaultTargets = await orca.settings.get('targets')
    return {
      workspace: { id: workspace.id, name: projectName, branch: workspace.branch, path: workspace.path },
      binary,
      configs,
      configPath,
      defaultTargets: typeof defaultTargets === 'string' ? defaultTargets : '',
      hasConfig: existsSync(configPath),
      hasPassword: (await loadPassword(orca, null)) !== '',
      running: activeTasks().length > 0
    }
  })

  // 密码存在 Orca 的加密 secrets 里，只在本机生效；带 host 时按主机单独保存
  orca.panels.handle('deploykit.savePassword', async (input) => {
    const value = typeof input?.password === 'string' ? input.password.trim() : ''
    const host = typeof input?.host === 'string' ? input.host.trim() : ''
    const key = host === '' ? SECRET_KEY : hostSecretKey(host)
    if (value === '') {
      await orca.secrets.delete(key).catch(() => undefined)
      return { saved: false }
    }
    await orca.secrets.set(key, value)
    return { saved: true }
  })

  // 主机清单来自 deploykit targets --json，供面板逐台保存密码；error 带回配置/主机读取失败原因
  orca.panels.handle('deploykit.hosts', async (input) => {
    const workspace = await resolveWorkspace(orca, input)
    const binary = await resolveBinary(orca, workspace)
    const configs = scanConfigs(workspace.path)
    const configPath = await resolveConfigPath(orca, workspace, input?.configPath, configs)
    const listing = await listHosts(binary, configPath, workspace.path)
    const rows = []
    for (const host of listing.hosts) {
      rows.push({
        name: host.name,
        ip: host.ip,
        user: host.user,
        port: host.port,
        tags: Array.isArray(host.tags) ? host.tags : [],
        hasPassword: (await hostPassword(orca, host.name)) !== ''
      })
    }
    return { hosts: rows, error: listing.error }
  })

  orca.panels.handle('deploykit.run', async (input) => startRun(orca, input))
  orca.panels.handle('deploykit.state', async (input) => snapshot(input))

  // 中途停止：只终止指定任务，避免并行时误杀其他项目的部署
  orca.panels.handle('deploykit.cancel', async (input) => {
    const task = resolveCancelTarget(input)
    if (!task || !task.child) {
      return { cancelled: false }
    }
    task.cancelled = true
    killProcessTree(task.child)
    return { cancelled: true }
  })

  orca.commands.register('deploykit.deploy', async () => {
    const started = await startRun(orca, { command: 'up' })
    return `部署已开始（${describeTargets(started.targets)}），面板可查看实时日志。`
  })
  orca.commands.register('deploykit.status', async () => {
    const started = await startRun(orca, { command: 'status' })
    return `状态查询已开始（${describeTargets(started.targets)}）。`
  })

  await updateStatusBar(orca)
}

/** 启动一次 deploykit 子进程；同配置互斥，跨配置按主机+目录互斥，其余允许并行。 */
async function startRun(orca, input) {
  const command = normalizeCommand(input?.command)
  const workspace = await resolveWorkspace(orca, input)
  const binary = await resolveBinary(orca, workspace)
  // 面板会传 targets 字符串（面板已预填插件设置里的默认目标）；命令入口未传时回退设置
  const targets = resolveRunTargets(input?.targets, await orca.settings.get('targets'))
  const configs = scanConfigs(workspace.path)
  const configPath = await resolveConfigPath(orca, workspace, input?.configPath, configs)
  if (!existsSync(configPath)) {
    throw new Error(
      `找不到部署配置：${configPath}（请确认工作区里有 deploy.yaml，或在插件设置里指定「部署配置路径」）`
    )
  }
  const args = buildArgs(command, targets, input)
  // 工作区根不一定就是项目目录，显式传绝对路径，deploykit 按它定位项目根
  args.push('--file', configPath)

  // 先取主机清单与配置里的远端目录，用于并发冲突检测和按主机注入密码
  const listing = await listHosts(binary, configPath, workspace.path)
  const lockKeys = buildLockKeys({ configPath, listing, targets })
  const password = await loadPassword(orca, input?.password)
  const hostPasswords = await collectHostPasswords(orca, listing, targets)

  // 所有 await 完成后再同步检查并登记任务，避免两个请求同时通过互斥检查
  assertNoConflict(lockKeys)
  const runId = ++nextRunId
  const task = {
    runId,
    workspaceId: workspace.id,
    configPath,
    label: taskLabel(workspace.path, configPath),
    command,
    targets,
    lockKeys,
    child: null,
    cancelled: false,
    running: true,
    startedAt: Date.now(),
    finishedAt: 0,
    ok: null,
    exitCode: null,
    logs: [],
    logChars: 0
  }
  tasks.set(runId, task)
  pruneTasks()
  orca.panels.post('deploykit.started', {
    runId,
    workspaceId: task.workspaceId,
    configPath: task.configPath,
    command,
    targets
  })

  const batch = createLogBatch(orca, task)
  emit(batch, `==> ${binaryLabel(binary)} ${args.join(' ')}`)
  emit(batch, `==> 工作目录 ${workspace.path}`)

  // 全局密码 + 按主机密码一起注入；主机专属变量优先，与 deploykit 的读取优先级一致
  const env = { ...process.env }
  if (password !== '') {
    env.DEPLOYKIT_PASSWORD = password
  }
  Object.assign(env, hostPasswords)

  let child
  try {
    child = spawn(binary.command, args, {
      cwd: workspace.path,
      windowsHide: true,
      env,
      // 非 Windows 让子进程自成进程组，取消时才能整组终止 mvn 等孙进程
      detached: process.platform !== 'win32'
    })
  } catch (error) {
    finish(orca, batch, task, 1, `${binaryLabel(binary)} 启动失败: ${error.message}`)
    throw error
  }
  task.child = child

  child.stdout.setEncoding('utf8')
  child.stderr.setEncoding('utf8')
  child.stdout.on('data', (chunk) => emit(batch, chunk))
  child.stderr.on('data', (chunk) => emit(batch, chunk))
  child.on('error', (error) => {
    // 多见于设置里路径写错或 PATH 里没有 deploykit
    const hint = error.code === 'ENOENT' ? '（未找到可执行文件，请在插件设置里填写 deploykit.exe 的完整路径）' : ''
    finish(orca, batch, task, 1, `${binaryLabel(binary)} 启动失败: ${error.message}${hint}`)
  })
  child.on('close', (code) => {
    if (!task.running) {
      return
    }
    finish(orca, batch, task, code ?? 1)
  })

  void updateStatusBar(orca)
  return { runId, command, targets, binary: binary.command }
}

/** 收尾：刷新剩余日志、记录结果、推送完成事件并弹通知。 */
function finish(orca, batch, task, code, errorText) {
  task.child = null
  if (errorText) {
    emit(batch, `[ERROR] ${errorText}`)
  }
  batch.flush()
  task.running = false
  task.ok = code === 0
  task.exitCode = code
  task.finishedAt = Date.now()
  pruneTasks()

  orca.panels.post('deploykit.done', {
    runId: task.runId,
    workspaceId: task.workspaceId,
    configPath: task.configPath,
    ok: task.ok,
    cancelled: task.cancelled,
    exitCode: code,
    command: task.command,
    targets: task.targets
  })
  void updateStatusBar(orca)
  orca.host
    .call('notifications.show', {
      title: `DeployKit ${task.label} ${task.command} ${task.ok ? '完成' : '失败'}`,
      body: `${describeTargets(task.targets)} · 退出码 ${code}`
    })
    .catch(() => undefined)
}

/** 把子进程输出按行拆开，批量推给面板，同时写入任务自己的内存日志。 */
function createLogBatch(orca, task) {
  let pending = []
  let buffered = ''
  let timer = null

  const flush = () => {
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
    if (pending.length === 0) {
      return
    }
    const lines = pending
    pending = []
    orca.panels.post('deploykit.log', {
      runId: task.runId,
      workspaceId: task.workspaceId,
      configPath: task.configPath,
      lines
    })
  }

  const schedule = () => {
    if (timer !== null) {
      return
    }
    timer = setTimeout(() => {
      timer = null
      flush()
    }, FLUSH_INTERVAL_MS)
  }

  const pushLine = (line) => {
    const text = line.length > MAX_LINE_CHARS ? `${line.slice(0, MAX_LINE_CHARS)}…` : line
    task.logs.push(text)
    task.logChars += text.length + 1
    // 超长时从头部丢弃，保持日志尾部最新
    while ((task.logChars > LOG_LIMIT || task.logs.length > 5000) && task.logs.length > 1) {
      task.logChars -= task.logs.shift().length + 1
    }
    pending.push(text)
    if (pending.length >= MAX_BATCH_LINES) {
      flush()
      return
    }
    schedule()
  }

  return {
    emit(text) {
      buffered += text
      let index = buffered.indexOf('\n')
      while (index >= 0) {
        pushLine(buffered.slice(0, index).replace(/\r$/, ''))
        buffered = buffered.slice(index + 1)
        index = buffered.indexOf('\n')
      }
    },
    flush() {
      if (buffered.length > 0) {
        pushLine(buffered.replace(/\r$/, ''))
        buffered = ''
      }
      flush()
    }
  }
}

/** 面板重新打开、切换工作区或配置后，按任务拿回对应状态与日志。 */
function snapshot(input) {
  const task = findTask(input)
  if (!task) {
    return { runId: 0, running: false, ok: null, exitCode: null, logs: '' }
  }
  return {
    runId: task.runId,
    workspaceId: task.workspaceId,
    configPath: task.configPath,
    running: task.running,
    command: task.command,
    targets: task.targets,
    startedAt: task.startedAt,
    finishedAt: task.finishedAt,
    ok: task.ok,
    exitCode: task.exitCode,
    logs: task.logs.join('\n')
  }
}

/** 按 runId 精确查找，否则按工作区+配置取最近一次任务；都未传时取全局最新任务。 */
function findTask(input) {
  const requestedId = Number(input?.runId)
  if (Number.isFinite(requestedId) && requestedId > 0) {
    return tasks.get(requestedId) ?? null
  }
  const workspaceId = typeof input?.workspaceId === 'string' ? input.workspaceId : ''
  const configPath = typeof input?.configPath === 'string' ? input.configPath : ''
  const normalizedConfig = configPath === '' ? '' : normalizeLocalPath(configPath)
  let latest = null
  for (const task of tasks.values()) {
    if (workspaceId !== '' && task.workspaceId !== workspaceId) {
      continue
    }
    if (normalizedConfig !== '' && normalizeLocalPath(task.configPath) !== normalizedConfig) {
      continue
    }
    if (!latest || task.runId > latest.runId) {
      latest = task
    }
  }
  return latest
}

function activeTasks() {
  return Array.from(tasks.values()).filter((task) => task.running)
}

/** 完成的任务只保留最近一批，避免任务表与日志长期占用内存。 */
function pruneTasks() {
  const finished = Array.from(tasks.values())
    .filter((task) => !task.running)
    .sort((left, right) => left.runId - right.runId)
  while (tasks.size > MAX_RETAINED_TASKS && finished.length > 0) {
    tasks.delete(finished.shift().runId)
  }
}

/** 停止目标：优先按 runId，其次按工作区+配置匹配运行中任务；缺少定位信息时才单任务兜底。 */
function resolveCancelTarget(input) {
  const requestedId = Number(input?.runId)
  if (Number.isFinite(requestedId) && requestedId > 0) {
    const task = tasks.get(requestedId)
    return task && task.running ? task : null
  }
  const workspaceId = typeof input?.workspaceId === 'string' ? input.workspaceId : ''
  const configPath = typeof input?.configPath === 'string' ? input.configPath : ''
  if (workspaceId !== '' || configPath !== '') {
    const task = findTask(input)
    return task && task.running ? task : null
  }
  const running = activeTasks()
  return running.length === 1 ? running[0] : null
}

/** workspace.list 才带本机路径；远端工作区（ssh/runtime）的路径在本机不可用。 */
async function resolveWorkspace(orca, input) {
  const workspaceId = typeof input?.workspaceId === 'string' && input.workspaceId !== ''
    ? input.workspaceId
    : await focusedWorkspaceId(orca)
  const result = await orca.host.call('workspace.list')
  const rows = Array.isArray(result?.workspaces) ? result.workspaces : []
  const row = rows.find((item) => item.id === workspaceId)
  if (!row) {
    throw new Error('没有找到当前工作区，请在 Orca 里打开一个本地项目')
  }
  if (row.hostId && row.hostId !== 'local') {
    throw new Error(`当前工作区在 ${row.hostId} 上，DeployKit 插件只能部署本机工作区`)
  }
  return row
}

async function focusedWorkspaceId(orca) {
  const context = await orca.host.call('workspace.readContext')
  return context?.workspaceId ?? null
}

/** 依次尝试设置里的路径、工作区自带的 exe、PATH 中的 deploykit。 */
async function resolveBinary(orca, workspace) {
  const configured = String((await orca.settings.get('binaryPath')) ?? '').trim()
  if (configured !== '') {
    return { command: configured, source: 'settings', available: commandAvailable(configured) }
  }
  const name = process.platform === 'win32' ? 'deploykit.exe' : 'deploykit'
  // 内置版：插件目录 bin/ 附带同版本 CLI，下载即用，不受 PATH 影响
  const bundled = join(pluginRoot, 'bin', name)
  if (existsSync(bundled)) {
    return { command: bundled, source: 'bundled', available: true }
  }
  const local = join(workspace.path, name)
  if (existsSync(local)) {
    return { command: local, source: 'workspace', available: true }
  }
  // PATH 里没有时再试常见安装目录，覆盖「解压到默认位置但没加 PATH」的用户
  for (const candidate of commonInstallPaths(name)) {
    if (existsSync(candidate)) {
      return { command: candidate, source: 'auto', available: true }
    }
  }
  // 装进 PATH 的开源用户不用配任何设置，这里顺手判断能否解析到
  return { command: name, source: 'path', available: commandAvailable(name) }
}

/** 常见安装位置：~bin、%LOCALAPPDATA%\Programs\deploykit、/usr/local/bin、Homebrew 等。 */
function commonInstallPaths(name) {
  const home = homedir()
  if (process.platform === 'win32') {
    const localAppData = process.env.LOCALAPPDATA ?? ''
    return [
      join(localAppData, 'Programs', 'deploykit', name),
      join(home, 'bin', name),
      join(home, '.deploykit', 'bin', name)
    ]
  }
  return ['/usr/local/bin/deploykit', '/opt/homebrew/bin/deploykit', join(home, '.local', 'bin', 'deploykit')]
}

/** 判断可执行文件是否可用：带路径的看文件，裸命令名遍历 PATH（不用 where，避免被当前目录误导）。 */
function commandAvailable(command) {
  if (isAbsolute(command) || command.includes('/') || command.includes('\\')) {
    return existsSync(command)
  }
  const dirs = String(process.env.PATH ?? '').split(process.platform === 'win32' ? ';' : ':')
  const names = process.platform === 'win32'
    ? [command, `${command}.exe`, `${command}.cmd`, `${command}.bat`]
    : [command]
  return dirs.some((dir) => dir !== '' && names.some((name) => existsSync(join(dir, name))))
}

/** 密码优先级：面板本次输入（顺手保存）> Orca 加密 secrets > 空（回落环境变量或私钥）。 */
async function loadPassword(orca, provided) {
  if (typeof provided === 'string' && provided.trim() !== '') {
    const value = provided.trim()
    await orca.secrets.set(SECRET_KEY, value).catch(() => undefined)
    return value
  }
  try {
    const saved = await orca.secrets.get(SECRET_KEY)
    return typeof saved === 'string' ? saved : ''
  } catch {
    // 没有 secrets 能力或系统无钥匙串时退回环境变量/私钥
    return ''
  }
}

/** 主机专属密码的 secrets 键；主机名统一小写，避免大小写造成重复条目。 */
function hostSecretKey(hostName) {
  return `sshPassword:${hostName.toLowerCase()}`
}

async function hostPassword(orca, hostName) {
  try {
    const saved = await orca.secrets.get(hostSecretKey(hostName))
    return typeof saved === 'string' ? saved : ''
  } catch {
    return ''
  }
}

/** 读取 deploykit targets --json；返回主机列表、远端目录与错误信息，旧版 CLI 缺少字段时降级处理。 */
async function listHosts(binary, configPath, cwd) {
  try {
    const output = await runCapture(binary.command, ['targets', '--json', '--file', configPath], cwd)
    const parsed = JSON.parse(output)
    return {
      hosts: Array.isArray(parsed.hosts) ? parsed.hosts : [],
      remoteDir: typeof parsed.remoteDir === 'string' ? parsed.remoteDir : '',
      unsupported: false,
      error: ''
    }
  } catch (error) {
    const message = error && error.message ? error.message : String(error)
    // 旧版 CLI 没有 targets 命令时保持可用，避免面板整体不可用
    if (message.includes('未知命令: targets')) {
      return { hosts: [], remoteDir: '', unsupported: true, error: '' }
    }
    return { hosts: [], remoteDir: '', unsupported: false, error: message || '读取配置失败' }
  }
}

/** 收集与本次目标匹配、且已保存密码的主机，转成 DEPLOYKIT_PASSWORD_<主机名大写>。 */
async function collectHostPasswords(orca, listing, targets) {
  const env = {}
  for (const host of matchTargets(listing.hosts, targets)) {
    const password = await hostPassword(orca, host.name)
    if (password !== '') {
      env[`DEPLOYKIT_PASSWORD_${envSuffix(host.name)}`] = password
    }
  }
  return env
}

/** 本机路径归一化：统一分隔符，Windows 下忽略大小写，避免同一配置因写法不同绕过互斥。 */
function normalizeLocalPath(value) {
  const normalized = String(value ?? '').replace(/\\/g, '/').replace(/\/+$/, '')
  return process.platform === 'win32' ? normalized.toLowerCase() : normalized
}

/** 远端目录归一化：去掉首尾空白、压缩重复斜杠并去掉末尾斜杠，与 deploykit 拼接目录的方式一致。 */
export function normalizeRemoteDir(value) {
  const raw = String(value ?? '').trim().replace(/\/+/g, '/')
  if (raw === '') {
    return ''
  }
  return raw.length > 1 ? raw.replace(/\/+$/, '') : raw
}

/** 主机身份优先用 ip:port，避免不同 SSH 别名指向同一台机器时无法识别冲突。 */
function hostIdentity(host) {
  const address = String(host?.ip || host?.name || '').toLowerCase()
  return `${address}:${host?.port || 22}`
}

/** 生成互斥锁键：同一配置一把锁；跨配置按选中的每台主机+部署目录加锁。 */
export function buildLockKeys(input) {
  const configPath = String(input?.configPath ?? '')
  const keys = [`config:${normalizeLocalPath(configPath)}`]
  const listing = input?.listing
  if (!listing || listing.unsupported) {
    // 旧版 CLI 无法解析目标主机，只能退回全局互斥，避免跨项目并发改同一台主机
    keys.push('global:*')
    return keys
  }
  const hosts = matchTargets(listing.hosts, input?.targets)
  if (hosts.length === 0) {
    return keys
  }
  const dir = normalizeRemoteDir(listing.remoteDir)
  for (const host of hosts) {
    const identity = hostIdentity(host)
    if (dir === '') {
      // 旧版 CLI 没有 remoteDir 时退回主机级互斥，比目录级更保守但安全
      keys.push(`host:${identity}`)
    } else {
      keys.push(`hostdir:${identity}|${dir}`)
    }
  }
  return keys
}

/** 启动前确认没有同配置任务、同主机目录任务，且未超过全局并发上限。 */
function assertNoConflict(lockKeys) {
  const running = activeTasks()
  if (running.length >= MAX_PARALLEL_TASKS) {
    throw new Error(`同时运行的任务已达上限（${MAX_PARALLEL_TASKS} 个），请等待其中一个结束`)
  }
  for (const task of running) {
    for (const key of lockKeys) {
      if (task.lockKeys.includes(key)) {
        throw new Error(conflictMessage(task, key))
      }
    }
  }
}

function conflictMessage(task, key) {
  if (key.startsWith('config:')) {
    return `该部署配置已有任务在运行（${task.label}），请等待结束后再操作`
  }
  if (key.startsWith('global:')) {
    return `当前 deploykit 版本无法解析目标主机，已有任务正在运行（${task.label}），请等待结束`
  }
  if (key.startsWith('host:')) {
    return `目标主机 ${key.slice('host:'.length)} 正被 ${task.label} 占用，请等待该任务结束`
  }
  const detail = key.slice('hostdir:'.length)
  const separator = detail.indexOf('|')
  const host = separator >= 0 ? detail.slice(0, separator) : detail
  const dir = separator >= 0 ? detail.slice(separator + 1) : ''
  return `目标主机 ${host} 的部署目录 ${dir} 正被 ${task.label} 占用，请等待该任务结束`
}

/** 面板/通知里展示的任务名：根配置用工作区目录名，子目录配置用模块目录名。 */
function taskLabel(workspacePath, configPath) {
  const configDir = dirname(configPath)
  if (normalizeLocalPath(configDir) === normalizeLocalPath(workspacePath)) {
    return basename(workspacePath)
  }
  return basename(configDir) || basename(workspacePath)
}

/** 与 deploykit 的 SelectHosts 一致：目标为空表示全部，否则匹配 name/ip/tags。 */
export function matchTargets(hosts, targets) {
  if (!Array.isArray(targets) || targets.length === 0) {
    return hosts
  }
  return hosts.filter((host) => targets.some((target) =>
    host.name === target || host.ip === target || (Array.isArray(host.tags) && host.tags.includes(target))))
}

/** 主机名转环境变量后缀：大写，非字母数字变下划线（与 deploykit 一致）。 */
export function envSuffix(hostName) {
  return String(hostName).toUpperCase().replace(/[^A-Z0-9]/g, '_')
}

/** 执行命令并收集输出，用于 targets --json 这类短命令。 */
function runCapture(command, args, cwd) {
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, { cwd, windowsHide: true })
    let stdout = ''
    let stderr = ''
    child.stdout.setEncoding('utf8')
    child.stderr.setEncoding('utf8')
    child.stdout.on('data', (chunk) => {
      stdout += chunk
    })
    child.stderr.on('data', (chunk) => {
      stderr += chunk
    })
    child.on('error', reject)
    child.on('close', (code) => {
      if (code === 0) {
        resolve(stdout)
        return
      }
      reject(new Error(stderr.trim() || `deploykit 退出码 ${code}`))
    })
  })
}

/** 部署配置路径，优先级：面板选择 > 插件设置 > 工作区根 > 唯一子目录候选。
 * 多模块仓库（如 SpringCloud3）里每个模块各有一份配置，靠面板下拉切换，不用改设置。
 */
async function resolveConfigPath(orca, workspace, requested, configs) {
  const preferred = [requested, await orca.settings.get('configPath')]
  for (const value of preferred) {
    const raw = String(value ?? '').trim()
    if (raw === '') {
      continue
    }
    const path = isAbsolute(raw) ? raw : join(workspace.path, raw)
    if (existsSync(path)) {
      return path
    }
  }
  const root = join(workspace.path, 'deploy.yaml')
  if (existsSync(root)) {
    return root
  }
  // 多份配置时默认选第一个（按目录名排序），面板下拉可切换
  return configs.length > 0 ? configs[0] : root
}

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

export function buildArgs(command, targets, input) {
  const args = command === 'plan' ? ['up'] : [command]
  args.push(...targets)
  if (targets.length === 0) {
    // 没指定目标时用 --all，等价于配置里的全部主机
    args.push('--all')
  }
  if (command === 'plan') {
    args.push('--dry-run', '--skip-build')
  }
  if (command === 'up') {
    if (input?.skipBuild === true) {
      args.push('--skip-build')
    }
    if (input?.skipUpload === true) {
      args.push('--skip-upload')
    }
    if (input?.autoRollback === true) {
      args.push('--auto-rollback')
    }
  }
  return args
}

/** Windows 下只杀直接子进程会留下 mvn 等孙进程，用 taskkill /T 整树终止；Unix 用进程组终止。 */
function killProcessTree(child) {
  if (process.platform === 'win32') {
    const killer = spawn('taskkill', ['/pid', String(child.pid), '/T', '/F'], { windowsHide: true })
    killer.on('error', () => {
      try {
        child.kill()
      } catch {
        // 进程可能已经退出
      }
    })
    return
  }
  try {
    // detached 启动的进程是进程组组长，负 pid 可整组发送信号
    process.kill(-child.pid, 'SIGTERM')
  } catch {
    try {
      child.kill('SIGTERM')
    } catch {
      // 进程可能已经退出
    }
  }
}

function normalizeCommand(value) {
  const command = typeof value === 'string' ? value : 'up'
  if (!COMMANDS.has(command)) {
    throw new Error(`不支持的操作: ${command}`)
  }
  return command
}

/** 解析本次部署目标：面板传空串表示用户明确选择全部主机，只有命令入口未传时才回退插件设置。 */
export function resolveRunTargets(inputTargets, settingsTargets) {
  const raw = inputTargets === undefined || inputTargets === null ? settingsTargets : inputTargets
  return parseTargets(raw)
}

/** 目标可以每行一个，也允许逗号分隔；顺带去掉空项和重复。 */
export function parseTargets(value) {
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

/** 状态栏常驻显示，让 worker 在插件启用期间保持运行，部署不会因空闲被停掉。 */
async function updateStatusBar(orca) {
  const running = activeTasks()
  const text = running.length > 0 ? `DeployKit ${running.length} 个任务运行中` : 'DeployKit'
  try {
    await orca.host.call('statusBar.update', {
      id: 'state',
      text,
      tooltip: running.length > 0
        ? running.map((task) => `${task.label} ${task.command}`).join('、')
        : 'DeployKit：点击查看部署状态'
    })
  } catch {
    // 旧版 Orca 没有 statusBar.update 时忽略，不影响部署
  }
}

function binaryLabel(binary) {
  return binary.source === 'path' ? 'deploykit' : binary.command
}

function describeTargets(targets) {
  return targets.length > 0 ? targets.join(', ') : '全部主机'
}

// 插件自己生成的提示行不带换行，这里统一补上，避免和多行输出粘成一行
function emit(batch, text) {
  const line = String(text)
  batch.emit(line.endsWith('\n') ? line : line + '\n')
}
