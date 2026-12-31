// VS Code 插件核心服务：复用 deploykit CLI，管理任务、密码、日志与并发互斥
const { spawn } = require('node:child_process')
const { existsSync } = require('node:fs')
const { basename } = require('node:path')
const vscode = require('vscode')
const {
  scanConfigs,
  resolveConfigPath,
  resolveRunTargets,
  matchTargets,
  envSuffix,
  buildArgs,
  buildLockKeys,
  taskLabel,
  describeTargets,
  normalizeLocalPath
} = require('./config')
const { resolveBinary, runCapture, binaryLabel } = require('./binary')
const {
  normalizeCommand,
  createLogBatch,
  killProcessTree,
  conflictMessage,
  hostSecretKey,
  emit
} = require('./task-utils')

const MAX_PARALLEL_TASKS = 3
const MAX_RETAINED_TASKS = 16
const SECRET_KEY = 'sshPassword'

function activeWorkspaceFolder() {
  const editor = vscode.window.activeTextEditor
  if (editor) {
    const folder = vscode.workspace.getWorkspaceFolder(editor.document.uri)
    if (folder) {
      return folder
    }
  }
  const folders = vscode.workspace.workspaceFolders || []
  return folders[0] || null
}

async function gitBranch(cwd) {
  try {
    const output = await runCapture('git', ['rev-parse', '--abbrev-ref', 'HEAD'], cwd)
    return output.trim()
  } catch {
    return ''
  }
}

class DeployService {
  constructor(options) {
    this.context = options.context
    this.postEvent = options.postEvent || (() => undefined)
    this.onStatusChange = options.onStatusChange || (() => undefined)
    this.tasks = new Map()
    this.nextRunId = 0
  }

  setting(key) {
    return vscode.workspace.getConfiguration('deploykit').get(key)
  }

  focusedWorkspaceId() {
    const folder = activeWorkspaceFolder()
    return folder ? folder.uri.toString() : null
  }

  resolveWorkspace(workspaceId) {
    const folders = vscode.workspace.workspaceFolders || []
    if (typeof workspaceId === 'string' && workspaceId !== '') {
      const matched = folders.find((folder) => folder.uri.toString() === workspaceId)
      if (matched) {
        return matched
      }
      throw new Error('没有找到当前工作区，请在 VS Code 里打开一个本地项目')
    }
    const active = activeWorkspaceFolder()
    if (active) {
      return active
    }
    throw new Error('没有找到当前工作区，请在 VS Code 里打开一个本地项目')
  }

  async info(input) {
    const workspace = this.resolveWorkspace(input && input.workspaceId)
    const workspacePath = workspace.uri.fsPath
    const binary = resolveBinary({
      extensionPath: this.context.extensionPath,
      workspacePath,
      configured: this.setting('binaryPath')
    })
    const configs = scanConfigs(workspacePath)
    const configPath = resolveConfigPath(workspacePath, null, this.setting('configPath'), configs)
    const defaultTargets = this.setting('targets')
    return {
      workspace: {
        id: workspace.uri.toString(),
        name: basename(workspacePath),
        branch: await gitBranch(workspacePath),
        path: workspacePath
      },
      binary,
      configs,
      configPath,
      defaultTargets: typeof defaultTargets === 'string' ? defaultTargets : '',
      hasConfig: existsSync(configPath),
      hasPassword: (await this.readSecret(SECRET_KEY)) !== '',
      running: this.activeTasks().length > 0
    }
  }

  async hosts(input) {
    const workspace = this.resolveWorkspace(input && input.workspaceId)
    const workspacePath = workspace.uri.fsPath
    const binary = resolveBinary({
      extensionPath: this.context.extensionPath,
      workspacePath,
      configured: this.setting('binaryPath')
    })
    const configs = scanConfigs(workspacePath)
    const configPath = resolveConfigPath(workspacePath, input && input.configPath, this.setting('configPath'), configs)
    const listing = await this.listHosts(binary, configPath, workspacePath)
    const rows = []
    for (const host of listing.hosts) {
      rows.push({
        name: host.name,
        ip: host.ip,
        user: host.user,
        port: host.port,
        tags: Array.isArray(host.tags) ? host.tags : [],
        hasPassword: (await this.readSecret(hostSecretKey(host.name))) !== ''
      })
    }
    return { hosts: rows, error: listing.error }
  }

  async savePassword(input) {
    const value = typeof (input && input.password) === 'string' ? input.password.trim() : ''
    const host = typeof (input && input.host) === 'string' ? input.host.trim() : ''
    const key = host === '' ? SECRET_KEY : hostSecretKey(host)
    if (value === '') {
      await this.context.secrets.delete(key).catch(() => undefined)
      return { saved: false }
    }
    await this.context.secrets.set(key, value)
    return { saved: true }
  }

  async run(input) {
    return this.startRun(input)
  }

  async state(input) {
    return this.snapshot(input)
  }

  async cancel(input) {
    const task = this.resolveCancelTarget(input)
    if (!task || !task.child) {
      return { cancelled: false }
    }
    task.cancelled = true
    killProcessTree(task.child)
    return { cancelled: true }
  }

  async readSecret(key) {
    try {
      const value = await this.context.secrets.get(key)
      return typeof value === 'string' ? value : ''
    } catch {
      return ''
    }
  }

  /** 密码优先级：面板本次输入（顺手保存）> VS Code 加密 SecretStorage > 空（回落环境变量或私钥）。 */
  async loadPassword(provided) {
    const value = typeof provided === 'string' ? provided.trim() : ''
    if (value !== '') {
      await this.context.secrets.set(SECRET_KEY, value).catch(() => undefined)
      return value
    }
    return this.readSecret(SECRET_KEY)
  }

  async hostPassword(hostName) {
    return this.readSecret(hostSecretKey(hostName))
  }

  async collectHostPasswords(listing, targets) {
    const env = {}
    for (const host of matchTargets(listing.hosts, targets)) {
      const password = await this.hostPassword(host.name)
      if (password !== '') {
        env[`DEPLOYKIT_PASSWORD_${envSuffix(host.name)}`] = password
      }
    }
    return env
  }

  /** 读取 deploykit targets --json；旧版 CLI 缺少 remoteDir 或 targets 命令时降级处理。 */
  async listHosts(binary, configPath, cwd) {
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
      if (message.includes('未知命令: targets')) {
        return { hosts: [], remoteDir: '', unsupported: true, error: '' }
      }
      return { hosts: [], remoteDir: '', unsupported: false, error: message || '读取配置失败' }
    }
  }

  async startRun(input) {
    const params = input || {}
    const command = normalizeCommand(params.command)
    const workspace = this.resolveWorkspace(params.workspaceId)
    const workspacePath = workspace.uri.fsPath
    const binary = resolveBinary({
      extensionPath: this.context.extensionPath,
      workspacePath,
      configured: this.setting('binaryPath')
    })
    const targets = resolveRunTargets(params.targets, this.setting('targets'))
    const configs = scanConfigs(workspacePath)
    const configPath = resolveConfigPath(workspacePath, params.configPath, this.setting('configPath'), configs)
    if (!existsSync(configPath)) {
      throw new Error(
        `找不到部署配置：${configPath}（请确认工作区里有 deploy.yaml，或在设置里指定「默认部署配置」）`
      )
    }
    const args = buildArgs(command, targets, params)
    args.push('--file', configPath)

    const listing = await this.listHosts(binary, configPath, workspacePath)
    const lockKeys = buildLockKeys({ configPath, listing, targets })
    const password = await this.loadPassword(params.password)
    const hostPasswords = await this.collectHostPasswords(listing, targets)

    // 所有 await 完成后再同步检查并登记任务，避免两个请求同时通过互斥检查
    this.assertNoConflict(lockKeys)
    const runId = ++this.nextRunId
    const task = {
      runId,
      workspaceId: workspace.uri.toString(),
      configPath,
      label: taskLabel(workspacePath, configPath),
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
    this.tasks.set(runId, task)
    this.pruneTasks()
    this.postEvent('deploykit.started', {
      runId,
      workspaceId: task.workspaceId,
      configPath: task.configPath,
      command,
      targets
    })

    const batch = createLogBatch(task, (payload) => this.postEvent('deploykit.log', payload))
    emit(batch, `==> ${binaryLabel(binary)} ${args.join(' ')}`)
    emit(batch, `==> 工作目录 ${workspacePath}`)

    const env = { ...process.env }
    if (password !== '') {
      env.DEPLOYKIT_PASSWORD = password
    }
    Object.assign(env, hostPasswords)

    let child
    try {
      child = spawn(binary.command, args, {
        cwd: workspacePath,
        windowsHide: true,
        env,
        detached: process.platform !== 'win32'
      })
    } catch (error) {
      this.finish(batch, task, 1, `${binaryLabel(binary)} 启动失败: ${error.message}`)
      throw error
    }
    task.child = child

    child.stdout.setEncoding('utf8')
    child.stderr.setEncoding('utf8')
    child.stdout.on('data', (chunk) => emit(batch, chunk))
    child.stderr.on('data', (chunk) => emit(batch, chunk))
    child.on('error', (error) => {
      const hint = error.code === 'ENOENT' ? '（未找到可执行文件，请在设置里填写 deploykit 的完整路径）' : ''
      this.finish(batch, task, 1, `${binaryLabel(binary)} 启动失败: ${error.message}${hint}`)
    })
    child.on('close', (code) => {
      if (!task.running) {
        return
      }
      this.finish(batch, task, code ?? 1)
    })

    this.updateStatus()
    return { runId, command, targets, binary: binary.command }
  }

  /** 收尾：刷新剩余日志、记录结果、推送完成事件并弹通知。 */
  finish(batch, task, code, errorText) {
    task.child = null
    if (errorText) {
      emit(batch, `[ERROR] ${errorText}`)
    }
    batch.flush()
    task.running = false
    task.ok = code === 0
    task.exitCode = code
    task.finishedAt = Date.now()
    this.pruneTasks()

    this.postEvent('deploykit.done', {
      runId: task.runId,
      workspaceId: task.workspaceId,
      configPath: task.configPath,
      ok: task.ok,
      cancelled: task.cancelled,
      exitCode: code,
      command: task.command,
      targets: task.targets
    })
    this.updateStatus()
    const message = `DeployKit ${task.label} ${task.command} ${task.ok ? '完成' : '失败'}（${describeTargets(task.targets)}，退出码 ${code}）`
    if (task.ok) {
      vscode.window.showInformationMessage(message)
    } else {
      vscode.window.showErrorMessage(message)
    }
  }

  snapshot(input) {
    const task = this.findTask(input)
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

  findTask(input) {
    const requestedId = Number(input && input.runId)
    if (Number.isFinite(requestedId) && requestedId > 0) {
      return this.tasks.get(requestedId) ?? null
    }
    const workspaceId = typeof (input && input.workspaceId) === 'string' ? input.workspaceId : ''
    const configPath = typeof (input && input.configPath) === 'string' ? input.configPath : ''
    const normalizedConfig = configPath === '' ? '' : normalizeLocalPath(configPath)
    let latest = null
    for (const task of this.tasks.values()) {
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

  activeTasks() {
    return Array.from(this.tasks.values()).filter((task) => task.running)
  }

  pruneTasks() {
    const finished = Array.from(this.tasks.values())
      .filter((task) => !task.running)
      .sort((left, right) => left.runId - right.runId)
    while (this.tasks.size > MAX_RETAINED_TASKS && finished.length > 0) {
      this.tasks.delete(finished.shift().runId)
    }
  }

  resolveCancelTarget(input) {
    const requestedId = Number(input && input.runId)
    if (Number.isFinite(requestedId) && requestedId > 0) {
      const task = this.tasks.get(requestedId)
      return task && task.running ? task : null
    }
    const workspaceId = typeof (input && input.workspaceId) === 'string' ? input.workspaceId : ''
    const configPath = typeof (input && input.configPath) === 'string' ? input.configPath : ''
    if (workspaceId !== '' || configPath !== '') {
      const task = this.findTask(input)
      return task && task.running ? task : null
    }
    const running = this.activeTasks()
    return running.length === 1 ? running[0] : null
  }

  assertNoConflict(lockKeys) {
    const running = this.activeTasks()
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

  updateStatus() {
    this.onStatusChange(this.activeTasks().map((task) => ({ label: task.label, command: task.command })))
  }
}

module.exports = { DeployService }
