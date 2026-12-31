// deploykit 可执行文件探测与短命令执行
const { spawn } = require('node:child_process')
const { accessSync, chmodSync, constants, existsSync } = require('node:fs')
const { homedir } = require('node:os')
const { isAbsolute, join } = require('node:path')
const { platform } = require('node:process')

const BINARY_NAME = platform === 'win32' ? 'deploykit.exe' : 'deploykit'

/** 依次尝试设置里的路径、插件内置 bin/、工作区、常见安装目录与 PATH。 */
function resolveBinary(options) {
  const configured = String((options && options.configured) || '').trim()
  if (configured !== '') {
    return { command: configured, source: 'settings', available: commandAvailable(configured) }
  }
  const bundled = join(options.extensionPath, 'bin', BINARY_NAME)
  if (existsSync(bundled)) {
    ensureExecutable(bundled)
    return { command: bundled, source: 'bundled', available: true }
  }
  const local = join(options.workspacePath, BINARY_NAME)
  if (existsSync(local)) {
    ensureExecutable(local)
    return { command: local, source: 'workspace', available: true }
  }
  for (const candidate of commonInstallPaths()) {
    if (existsSync(candidate)) {
      return { command: candidate, source: 'auto', available: true }
    }
  }
  return { command: BINARY_NAME, source: 'path', available: commandAvailable(BINARY_NAME) }
}

/** 常见安装位置：%LOCALAPPDATA%\Programs\deploykit、~/bin、/usr/local/bin、Homebrew 等。 */
function commonInstallPaths() {
  const home = homedir()
  if (platform === 'win32') {
    const localAppData = process.env.LOCALAPPDATA ?? ''
    return [
      join(localAppData, 'Programs', 'deploykit', BINARY_NAME),
      join(home, 'bin', BINARY_NAME),
      join(home, '.deploykit', 'bin', BINARY_NAME)
    ]
  }
  return ['/usr/local/bin/deploykit', '/opt/homebrew/bin/deploykit', join(home, '.local', 'bin', 'deploykit')]
}

/** VSIX 解压可能丢失可执行位，Unix 下发现不可执行时补上权限。 */
function ensureExecutable(command) {
  if (platform === 'win32') {
    return
  }
  try {
    accessSync(command, constants.X_OK)
  } catch {
    try {
      chmodSync(command, 0o755)
    } catch {
      // 无权限修改时交给 spawn 报错
    }
  }
}

/** 带路径的看文件，裸命令名遍历 PATH（不用 where，避免被当前目录误导）。 */
function commandAvailable(command) {
  if (isAbsolute(command) || command.includes('/') || command.includes('\\')) {
    return existsSync(command)
  }
  const dirs = String(process.env.PATH ?? '').split(platform === 'win32' ? ';' : ':')
  const names = platform === 'win32'
    ? [command, `${command}.exe`, `${command}.cmd`, `${command}.bat`]
    : [command]
  return dirs.some((dir) => dir !== '' && names.some((name) => existsSync(join(dir, name))))
}

/** 执行命令并收集输出，用于 targets --json、git 这类短命令。 */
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
      reject(new Error(stderr.trim() || `${command} 退出码 ${code}`))
    })
  })
}

function binaryLabel(binary) {
  return binary.source === 'path' ? 'deploykit' : binary.command
}

module.exports = { resolveBinary, commandAvailable, runCapture, binaryLabel }
