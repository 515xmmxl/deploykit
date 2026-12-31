// 任务运行辅助：日志分批、进程树终止、冲突提示与参数规范化
const { spawn } = require('node:child_process')

const LOG_LIMIT = 200_000
const MAX_LINE_CHARS = 4000
const FLUSH_INTERVAL_MS = 150
const MAX_BATCH_LINES = 50
const COMMANDS = new Set(['plan', 'up', 'status', 'rollback'])

function normalizeCommand(value) {
  const command = typeof value === 'string' ? value : 'up'
  if (!COMMANDS.has(command)) {
    throw new Error(`不支持的操作: ${command}`)
  }
  return command
}

/** 把子进程输出按行拆开，批量推送并写入任务自己的内存日志。 */
function createLogBatch(task, postLog) {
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
    postLog({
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

/** Windows 下用 taskkill /T 整树终止；Unix 向 detached 进程组发送信号。 */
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
    process.kill(-child.pid, 'SIGTERM')
  } catch {
    try {
      child.kill('SIGTERM')
    } catch {
      // 进程可能已经退出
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

/** 主机专属密码的 SecretStorage 键；主机名统一小写，避免大小写造成重复条目。 */
function hostSecretKey(hostName) {
  return `sshPassword:${hostName.toLowerCase()}`
}

function emit(batch, text) {
  const line = String(text)
  batch.emit(line.endsWith('\n') ? line : line + '\n')
}

module.exports = {
  normalizeCommand,
  createLogBatch,
  killProcessTree,
  conflictMessage,
  hostSecretKey,
  emit
}
