// 编码组合框：自定义下拉，深色列表 + 选中项浅蓝高亮。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//   1. 原生 <select> 的弹出层由浏览器绘制，无法套深色主题，故改为自绘列表。
//   2. 键盘必须可用：Enter/Space 展开、上下键移动、Esc 关闭、点击外部关闭。
//   3. 触发器宽度固定，避免选项文本长度差异导致状态栏跳动。
import { useEffect, useRef, useState } from 'react'

interface Props {
  value: string
  options: string[]
  onChange: (value: string) => void
  /** 触发器与列表的 testid 前缀 */
  testId: string
  label: string
}

export default function EncodingSelect({ value, options, onChange, testId, label }: Props) {
  const [open, setOpen] = useState(false)
  const [activeIndex, setActiveIndex] = useState(() => Math.max(0, options.indexOf(value)))
  const wrapRef = useRef<HTMLDivElement>(null)

  // 点击外部关闭
  useEffect(() => {
    if (!open) return
    const onPointerDown = (event: MouseEvent) => {
      if (!wrapRef.current?.contains(event.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', onPointerDown)
    return () => document.removeEventListener('mousedown', onPointerDown)
  }, [open])

  const commit = (next: string) => {
    onChange(next)
    setOpen(false)
  }

  return (
    <div className="status-bar-combo" ref={wrapRef} data-testid={testId}>
      <button
        type="button"
        className="status-bar-combo-trigger"
        data-testid={`${testId}-trigger`}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={label}
        title={value}
        onClick={() => setOpen((v) => !v)}
        onKeyDown={(event) => {
          if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
            event.preventDefault()
            if (!open) { setOpen(true); return }
            const step = event.key === 'ArrowDown' ? 1 : -1
            setActiveIndex((i) => (i + step + options.length) % options.length)
          } else if (event.key === 'Enter' || event.key === ' ') {
            event.preventDefault()
            if (open) commit(options[activeIndex])
            else setOpen(true)
          } else if (event.key === 'Escape') {
            setOpen(false)
          }
        }}
      >
        <span>{value}</span>
        <span className={`status-bar-combo-caret${open ? ' is-open' : ''}`} aria-hidden="true" />
      </button>

      {open && (
        <ul className="status-bar-combo-list" role="listbox" data-testid={`${testId}-list`} aria-label={label}>
          {options.map((item, index) => (
            <li key={item}>
              <button
                type="button"
                role="option"
                aria-selected={item === value}
                className={`status-bar-combo-option${item === value ? ' is-selected' : ''}${index === activeIndex ? ' is-active' : ''}`}
                data-testid={`${testId}-option-${item}`}
                title={item}
                onMouseEnter={() => setActiveIndex(index)}
                onClick={() => commit(item)}
              >
                {item}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
