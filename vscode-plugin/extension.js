// VS Code 扩展入口：注册侧边栏 WebView，把面板的 orca.plugin 请求转给 DeployService
const { existsSync, readFileSync } = require('node:fs')
const { join } = require('node:path')
const vscode = require('vscode')
const { DeployService } = require('./lib/deploy-service')
const { buildWebviewHtml } = require('./lib/webview')
const { describeTargets } = require('./lib/config')

let currentView = null
let statusBarItem = null
let lastWorkspaceId = null

function postEvent(name, payload) {
  if (currentView) {
    currentView.webview.postMessage({ type: 'event', name, payload })
  }
}

function updateStatusBar(tasks) {
  if (!statusBarItem) {
    return
  }
  const running = Array.isArray(tasks) ? tasks : []
  statusBarItem.text = running.length > 0 ? `DeployKit ${running.length} 个任务运行中` : 'DeployKit'
  statusBarItem.tooltip = running.length > 0
    ? running.map((task) => `${task.label} ${task.command}`).join('、')
    : 'DeployKit：点击查看部署状态'
  statusBarItem.show()
}

/** 打包后的扩展带 panel.html；仓库内直接运行时复用 orca-plugin 的面板源文件。 */
function loadPanelTemplate(context) {
  const local = join(context.extensionPath, 'panel.html')
  if (existsSync(local)) {
    return readFileSync(local, 'utf8')
  }
  const shared = join(context.extensionPath, '..', 'orca-plugin', 'panel.html')
  if (existsSync(shared)) {
    return readFileSync(shared, 'utf8')
  }
  throw new Error('未找到 panel.html，请确认插件目录完整或从仓库源码运行')
}

async function dispatch(service, method, params) {
  switch (method) {
    case 'deploykit.info':
    case 'deploykit.hosts':
    case 'deploykit.savePassword':
    case 'deploykit.run':
    case 'deploykit.state':
    case 'deploykit.cancel':
      return service[method.slice('deploykit.'.length)](params)
    case 'vscode.openExternal': {
      const opened = await vscode.env.openExternal(vscode.Uri.parse(String((params && params.url) || '')))
      return { opened: Boolean(opened) }
    }
    default:
      throw new Error(`未知请求: ${method}`)
  }
}

async function handleMessage(service, webview, message) {
  if (!message || message.type !== 'request') {
    return
  }
  try {
    const value = await dispatch(service, message.method, message.params || {})
    if (message.method === 'deploykit.info' && value && value.workspace) {
      lastWorkspaceId = value.workspace.id
    }
    await webview.postMessage({ type: 'response', id: message.id, ok: true, value })
  } catch (error) {
    const detail = {
      message: error && error.message ? error.message : String(error),
      code: error && error.code
    }
    await webview.postMessage({ type: 'response', id: message.id, ok: false, error: detail })
  }
}

function notifyWorkspaceChanged(service) {
  const workspaceId = service.focusedWorkspaceId()
  if (!workspaceId || workspaceId === lastWorkspaceId) {
    return
  }
  lastWorkspaceId = workspaceId
  postEvent('workspace.changed', { context: { workspaceId } })
}

async function runCommand(service, command, verb) {
  try {
    const started = await service.run({ command })
    const message = `${verb}（${describeTargets(started.targets)}），面板可查看实时日志。`
    vscode.window.showInformationMessage(message)
    return message
  } catch (error) {
    const message = error && error.message ? error.message : String(error)
    vscode.window.showErrorMessage(`DeployKit 启动失败：${message}`)
    return message
  }
}

function activate(context) {
  statusBarItem = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 100)
  statusBarItem.command = 'deploykit.status'
  context.subscriptions.push(statusBarItem)
  updateStatusBar([])

  const service = new DeployService({
    context,
    postEvent,
    onStatusChange: updateStatusBar
  })

  const provider = {
    resolveWebviewView(view) {
      currentView = view
      lastWorkspaceId = service.focusedWorkspaceId()
      view.webview.options = { enableScripts: true }
      const messageSub = view.webview.onDidReceiveMessage((message) => {
        void handleMessage(service, view.webview, message)
      })
      view.webview.html = buildWebviewHtml(loadPanelTemplate(context), view.webview)
      view.onDidDispose(() => {
        messageSub.dispose()
        if (currentView === view) {
          currentView = null
        }
      })
    }
  }

  context.subscriptions.push(
    vscode.window.registerWebviewViewProvider('deploykit.panel', provider, {
      webviewOptions: { retainContextWhenHidden: true }
    }),
    vscode.commands.registerCommand('deploykit.deploy', () => runCommand(service, 'up', '部署已开始')),
    vscode.commands.registerCommand('deploykit.status', () => runCommand(service, 'status', '状态查询已开始')),
    vscode.window.onDidChangeActiveTextEditor(() => notifyWorkspaceChanged(service)),
    vscode.workspace.onDidChangeWorkspaceFolders(() => notifyWorkspaceChanged(service))
  )
}

function deactivate() {
  currentView = null
  statusBarItem = null
}

module.exports = { activate, deactivate }
