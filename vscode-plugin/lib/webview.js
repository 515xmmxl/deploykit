// 复用 orca-plugin/panel.html：注入 VS Code 主题变量与 orca API 桥接脚本
const { randomBytes } = require('node:crypto')

const THEME_STYLE = `
      :root {
        --orca-foreground: var(--vscode-foreground);
        --orca-background: var(--vscode-sideBar-background, transparent);
        --orca-muted-foreground: var(--vscode-descriptionForeground, #999);
        --orca-border: var(--vscode-widget-border, var(--vscode-panel-border, #555));
        --orca-input-background: var(--vscode-input-background, transparent);
        --orca-secondary: var(--vscode-button-secondaryBackground, #2a2a2a);
        --orca-primary: var(--vscode-button-background, #3b82f6);
      }
      body {
        font-family: var(--vscode-font-family, system-ui, sans-serif);
        font-size: var(--vscode-font-size, 13px);
        background: var(--vscode-sideBar-background, transparent);
      }
      body.vscode-light pre.log {
        background: rgba(127, 127, 127, 0.12);
      }
      body.vscode-high-contrast pre.log {
        border-color: var(--vscode-contrastBorder, #fff);
      }
`

// 面板原本调用 orca.plugin.request/on 与 orca.on；这里转成 VS Code webview 消息
const BRIDGE = `
      (function () {
        var vscode = acquireVsCodeApi()
        var pending = new Map()
        var handlers = new Map()
        var seq = 0
        function on(name, callback) {
          var list = handlers.get(name) || []
          list.push(callback)
          handlers.set(name, list)
        }
        function emit(name, payload) {
          var list = handlers.get(name) || []
          list.forEach(function (callback) {
            try {
              callback(payload)
            } catch (error) {
              console.error(error)
            }
          })
        }
        function request(method, params) {
          return new Promise(function (resolve, reject) {
            var id = ++seq
            pending.set(id, { resolve: resolve, reject: reject })
            vscode.postMessage({ type: 'request', id: id, method: method, params: params || {} })
          })
        }
        window.orca = {
          plugin: {
            request: request,
            on: on
          },
          on: on,
          shell: {
            openExternal: function (url) {
              return request('vscode.openExternal', { url: url })
            }
          }
        }
        window.addEventListener('message', function (event) {
          var message = event.data
          if (!message || typeof message !== 'object') {
            return
          }
          if (message.type === 'response') {
            var item = pending.get(message.id)
            if (!item) {
              return
            }
            pending.delete(message.id)
            if (message.ok) {
              item.resolve(message.value)
              return
            }
            var error = new Error(message.error && message.error.message ? message.error.message : '请求失败')
            if (message.error && message.error.code) {
              error.code = message.error.code
            }
            item.reject(error)
            return
          }
          if (message.type === 'event') {
            emit(message.name, message.payload)
          }
        })
      })()
`

function buildWebviewHtml(rawHtml, webview) {
  const nonce = randomBytes(16).toString('base64')
  const csp = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src ${webview.cspSource} 'unsafe-inline'; script-src 'nonce-${nonce}';">`
  let html = rawHtml.replace('</head>', `  ${csp}\n  <style>${THEME_STYLE}</style>\n</head>`)
  const marker = '<script>'
  const index = html.indexOf(marker)
  if (index < 0) {
    return html
  }
  const before = html.slice(0, index)
  const after = html.slice(index + marker.length)
  html = `${before}<script nonce="${nonce}">${BRIDGE}</script>\n    <script nonce="${nonce}">${after}`
  return html
}

module.exports = { buildWebviewHtml }
