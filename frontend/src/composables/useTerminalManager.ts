import { Terminal } from '@xterm/xterm'
import { Events } from '@wailsio/runtime'
import { useTerminalStore } from '../stores/terminal'
import { useSFTPStore } from '../stores/sftp'
import i18n from '../locales'

const terminals = new Map<string, Terminal>()
const disconnectedSessions = new Set<string>()
let listenerRegistered = false

function ensureListener() {
  if (listenerRegistered) return
  listenerRegistered = true
  Events.On('terminal:stdout', (ev: any) => {
    const d = ev?.data
    if (d?.sessionID && d?.data) {
      const term = terminals.get(d.sessionID)
      if (term) term.write(d.data)
    }
  })
  Events.On('terminal:cwd', (ev: any) => {
    const d = ev?.data
    if (d?.sessionID && d?.path && (d.source === 'osc7' || d.source === 'prompt' || d.source === 'basename')) {
      useTerminalStore().setSessionCwd(d.sessionID, d.path, d.source)
    }
  })
  Events.On('terminal:closed', (ev: any) => {
    const d = ev?.data
    if (d?.sessionID) {
      disconnectedSessions.add(d.sessionID)
      const terminalStore = useTerminalStore()
      terminalStore.markTabDisconnected(d.sessionID)
      const term = terminals.get(d.sessionID)
      if (term) {
        term.write(`\r\n\x1b[33m${i18n.global.t('tab.disconnectedNotice')}\x1b[0m\r\n`)
      }
      // 该连接已无存活会话：SFTP 面板数据随连接一并过期，重连成功后
      // 由 refreshIfStale 自动重载（ISSUE-0046）。
      const connID = terminalStore.tabs.find(t => t.id === d.sessionID)?.connectionID
      if (connID && !terminalStore.tabs.some(t => t.connectionID === connID && t.connected)) {
        useSFTPStore().markPanelStale(connID)
      }
    }
  })
}

export function useTerminalManager() {
  ensureListener()

  function registerTerminal(sessionID: string, term: Terminal) {
    terminals.set(sessionID, term)
  }

  function unregisterTerminal(sessionID: string) {
    terminals.delete(sessionID)
    disconnectedSessions.delete(sessionID)
  }

  function isDisconnected(sessionID: string): boolean {
    return disconnectedSessions.has(sessionID)
  }

  function clearDisconnected(sessionID: string) {
    disconnectedSessions.delete(sessionID)
  }

  return { registerTerminal, unregisterTerminal, isDisconnected, clearDisconnected }
}
