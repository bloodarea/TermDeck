// 终端状态属性：把滚动位置、缓冲区行数与连接代次写成不可见 data-term-*，让自动化能判断「看的是历史还是最新」。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 只写 DOM 属性，不进 React 状态——每次输出 setState 会拖慢输入延迟。
//  2. 值未变不写并合并到动画帧；属性不参与样式，不得改为改 class 或内联样式。
import type { Terminal } from '@xterm/xterm'

/** 视口是否停在最新一行：viewportY < baseY 表示用户向上翻过，屏幕上是历史内容。 */
export type TerminalScrollState = 'bottom' | 'history'

export interface TerminalStateSnapshot {
  scroll: TerminalScrollState
  bufferLines: number
  viewportRows: number
}

/** 读取缓冲区快照；只读，不改滚动位置。 */
export function readTerminalState(term: Pick<Terminal, 'buffer' | 'rows'>): TerminalStateSnapshot {
  const buffer = term.buffer.active
  return {
    scroll: buffer.viewportY >= buffer.baseY ? 'bottom' : 'history',
    bufferLines: buffer.length,
    viewportRows: term.rows,
  }
}

/** 写属性；不改可见样式、不改滚动、不动焦点。 */
export function applyTerminalState(element: HTMLElement, state: TerminalStateSnapshot, generation: number): void {
  element.dataset.termScroll = state.scroll
  element.dataset.termBufferLines = String(state.bufferLines)
  element.dataset.termViewportRows = String(state.viewportRows)
  element.dataset.termGeneration = String(generation)
}

export interface TerminalStateBinding {
  /** 立即按当前缓冲区重算一次（挂载、重连后调用）。 */
  sync: () => void
  /** 解除监听；终端 dispose 前必须调用。 */
  dispose: () => void
}

/**
 * 绑定 xterm 事件，实时维护 data-term-* 属性。
 * generation 由调用方注入，绑定本身不推断连接代次。
 */
export function bindTerminalStateAttrs(
  term: Terminal,
  element: HTMLElement,
  readGeneration: () => number,
): TerminalStateBinding {
  element.dataset.termRoot = 'xterm'
  let frame = 0
  let signature = ''
  const flush = () => {
    frame = 0
    const generation = readGeneration()
    const state = readTerminalState(term)
    const next = `${state.scroll}|${state.bufferLines}|${state.viewportRows}|${generation}`
    if (next === signature) return
    signature = next
    applyTerminalState(element, state, generation)
  }
  const schedule = () => {
    if (frame) return
    // 后台标签页拿不到动画帧；直接写，避免属性停在旧值。
    if (typeof requestAnimationFrame !== 'function'
      || typeof document === 'undefined'
      || document.visibilityState !== 'visible') { flush(); return }
    frame = requestAnimationFrame(flush)
  }
  const subscriptions = [term.onScroll(schedule), term.onWriteParsed(schedule), term.onResize(schedule)]
  // xterm 6 的 DOM 渲染器下 .xterm-viewport 的 scrollHeight 恒等于 clientHeight，
  // 个别滚轮路径不冒泡成 onScroll，补一条被动 wheel 监听兜底。
  element.addEventListener('wheel', schedule, { passive: true })
  flush()
  return {
    sync: flush,
    dispose: () => {
      for (const subscription of subscriptions) subscription.dispose()
      element.removeEventListener('wheel', schedule)
      if (frame) { cancelAnimationFrame(frame); frame = 0 }
    },
  }
}
