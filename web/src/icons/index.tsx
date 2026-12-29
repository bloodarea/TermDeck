// 自绘 SVG 图标库：全部按界面所需图标语义自绘，不使用任何原始素材。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 统一 1em 尺寸 + currentColor，颜色由外层 CSS 控制，禁止在图标内写死色值。
//  2. 图标名必须与界面语义一致（见 DELIVERY-PLAN §2），便于逐区域比对。
import type { SVGProps } from 'react'

export type IconProps = SVGProps<SVGSVGElement> & { size?: number }

/** 统一外壳：24 视口、线性描边、继承文字颜色。 */
function Svg({ size = 16, children, ...rest }: IconProps) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.6}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
      {...rest}
    >
      {children}
    </svg>
  )
}

/* ===== 标题栏 / 窗口控制 ===== */

export const IconMinimize = (p: IconProps) => (
  <Svg {...p}>
    <path d="M5 12h14" />
  </Svg>
)

export const IconMaximize = (p: IconProps) => (
  <Svg {...p}>
    <rect x="5" y="5" width="14" height="14" rx="1.5" />
  </Svg>
)

export const IconClose = (p: IconProps) => (
  <Svg {...p}>
    <path d="M6 6l12 12M18 6L6 18" />
  </Svg>
)

export const IconMenuFold = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4 6h16M4 12h10M4 18h16" />
    <path d="M20 9l-3 3 3 3" />
  </Svg>
)

export const IconMenuUnfold = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4 6h16M10 12h10M4 18h16" />
    <path d="M4 9l3 3-3 3" />
  </Svg>
)

/* ===== 侧栏 / 会话 ===== */

export const IconSearch = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="11" cy="11" r="6" />
    <path d="M20 20l-4.5-4.5" />
  </Svg>
)

export const IconSync = (p: IconProps) => (
  <Svg {...p}>
    <path d="M20 12a8 8 0 1 1-2.3-5.6" />
    <path d="M20 4v5h-5" />
  </Svg>
)

export const IconPlus = (p: IconProps) => (
  <Svg {...p}>
    <path d="M12 5v14M5 12h14" />
  </Svg>
)

export const IconCaretRight = (p: IconProps) => (
  <Svg {...p}>
    <path d="M9 6l6 6-6 6" />
  </Svg>
)

/** 分组文件夹：分组标题左侧的语义图标。 */
export const IconFolder = (p: IconProps) => (
  <Svg {...p}>
    <path d="M3 7.5A1.5 1.5 0 0 1 4.5 6h4l2 2h9A1.5 1.5 0 0 1 21 9.5v8A1.5 1.5 0 0 1 19.5 19h-15A1.5 1.5 0 0 1 3 17.5v-10z" />
  </Svg>
)

/** 更多操作（⋯）：分组悬浮操作里的下拉入口。 */
export const IconMore = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="5.5" cy="12" r="1.4" fill="currentColor" stroke="none" />
    <circle cx="12" cy="12" r="1.4" fill="currentColor" stroke="none" />
    <circle cx="18.5" cy="12" r="1.4" fill="currentColor" stroke="none" />
  </Svg>
)

export const IconCaretDown = (p: IconProps) => (
  <Svg {...p}>
    <path d="M6 9l6 6 6-6" />
  </Svg>
)

export const IconDesktop = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3" y="4" width="18" height="12" rx="1.5" />
    <path d="M8 20h8M12 16v4" />
  </Svg>
)

export const IconLaptop = (p: IconProps) => (
  <Svg {...p}>
    <rect x="4" y="5" width="16" height="10" rx="1.5" />
    <path d="M2 19h20" />
  </Svg>
)

export const IconBlock = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="12" r="8" />
    <path d="M7 7l10 10" />
  </Svg>
)

export const IconLock = (p: IconProps) => (
  <Svg {...p}>
    <rect x="5" y="10" width="14" height="10" rx="2" />
    <path d="M8 10V7a4 4 0 0 1 8 0v3" />
  </Svg>
)

export const IconVerticalAlignMiddle = (p: IconProps) => (
  <Svg {...p}>
    <path d="M3 12h18" />
    <path d="M8 6l4-3 4 3M8 18l4 3 4-3" />
  </Svg>
)

/* ===== 右键菜单 ===== */

export const IconForm = (p: IconProps) => (
  <Svg {...p}>
    <rect x="4" y="3" width="16" height="18" rx="2" />
    <path d="M8 8h8M8 12h8M8 16h5" />
  </Svg>
)

export const IconSwap = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4 8h13l-3-3M20 16H7l3 3" />
  </Svg>
)

export const IconEdit = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4 20h4L19 9l-4-4L4 16v4z" />
    <path d="M14 6l4 4" />
  </Svg>
)

export const IconDelete = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4 7h16M9 7V5h6v2M6 7l1 13h10l1-13" />
    <path d="M10 11v6M14 11v6" />
  </Svg>
)

export const IconRedo = (p: IconProps) => (
  <Svg {...p}>
    <path d="M20 10a8 8 0 1 0-2.3 9" />
    <path d="M20 4v6h-6" />
  </Svg>
)

export const IconFileDone = (p: IconProps) => (
  <Svg {...p}>
    <path d="M6 3h8l4 4v14H6z" />
    <path d="M14 3v4h4" />
    <path d="M9 14l2 2 4-4" />
  </Svg>
)

export const IconCopy = (p: IconProps) => (
  <Svg {...p}>
    <rect x="8" y="8" width="12" height="12" rx="2" />
    <path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" />
  </Svg>
)

export const IconBgColors = (p: IconProps) => (
  <Svg {...p}>
    <path d="M12 3l7 7-7 7-7-7z" />
    <path d="M5 18h14" />
  </Svg>
)

export const IconRight = (p: IconProps) => (
  <Svg {...p}>
    <path d="M9 6l6 6-6 6" />
  </Svg>
)

/* ===== 顶部菜单 / 其他 ===== */

export const IconSetting = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="12" r="3" />
    <path d="M12 3v2.5M12 18.5V21M3 12h2.5M18.5 12H21M5.6 5.6l1.8 1.8M16.6 16.6l1.8 1.8M18.4 5.6l-1.8 1.8M7.4 16.6l-1.8 1.8" />
  </Svg>
)

export const IconCommand = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3" y="4" width="18" height="16" rx="2" />
    <path d="M7 9l2.5 2.5L7 14M12 15h5" />
  </Svg>
)

export const IconCloud = (p: IconProps) => (
  <Svg {...p}>
    <path d="M7 18a4 4 0 0 1 .6-7.96A5.5 5.5 0 0 1 18 10.5a3.5 3.5 0 0 1-.5 7.5z" />
  </Svg>
)

export const IconSupport = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="12" r="8" />
    <path d="M9.5 9.5a2.5 2.5 0 1 1 3.5 2.3c-.7.4-1 .9-1 1.7" />
    <path d="M12 17h.01" />
  </Svg>
)

export const IconHelp = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="12" r="8" />
    <path d="M12 16v-4M12 8h.01" />
  </Svg>
)

export const IconShare = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="6" cy="12" r="2.5" />
    <circle cx="18" cy="6" r="2.5" />
    <circle cx="18" cy="18" r="2.5" />
    <path d="M8.2 10.8l7.6-3.6M8.2 13.2l7.6 3.6" />
  </Svg>
)

export const IconTerminal = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3" y="4" width="18" height="16" rx="2" />
    <path d="M7 9l3 3-3 3M13 15h4" />
  </Svg>
)

export const IconHome = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4 11l8-7 8 7v9H4z" />
    <path d="M9 20v-6h6v6" />
  </Svg>
)

export const IconSplitHorizontal = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3" y="4" width="18" height="16" rx="1.5" />
    <path d="M12 4v16" />
  </Svg>
)

export const IconSplitVertical = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3" y="4" width="18" height="16" rx="1.5" />
    <path d="M3 12h18" />
  </Svg>
)

/* ===== 终端连接状态（颜色与动画由状态栏控制） ===== */

export const IconConnectionConnected = (p: IconProps) => (
  <Svg {...p}><circle cx="12" cy="12" r="7" fill="currentColor" stroke="none" /></Svg>
)

export const IconConnectionConnecting = (p: IconProps) => (
  <Svg {...p}><path d="M12 4a8 8 0 1 1-8 8" strokeWidth={2.5} /></Svg>
)

export const IconConnectionDisconnected = (p: IconProps) => (
  <Svg {...p}><circle cx="12" cy="12" r="7" strokeWidth={2} /></Svg>
)

export const IconConnectionError = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="12" r="9" />
    <path d="M12 7v6" strokeWidth={2} />
    <circle cx="12" cy="17" r="1" fill="currentColor" stroke="none" />
  </Svg>
)

/* ===== 主题切换 ===== */

export const IconSun = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="12" r="4" />
    <path d="M12 2v2M12 20v2M2 12h2M20 12h2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M19.1 4.9l-1.4 1.4M6.3 17.7l-1.4 1.4" />
  </Svg>
)

export const IconMoon = (p: IconProps) => (
  <Svg {...p}>
    <path d="M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5z" />
  </Svg>
)

/* ===== 面板工具栏：独立自绘几何，保留已有同语义图标的所有导出 ===== */

export const IconPaneHierarchy = (p: IconProps) => (
  <Svg {...p}>
    <rect x="9" y="3" width="6" height="5" rx="0.5" />
    <rect x="3" y="16" width="6" height="5" rx="0.5" />
    <rect x="15" y="16" width="6" height="5" rx="0.5" />
    <path d="M12 8v4M6 16v-4h12v4" />
  </Svg>
)

export const IconPaneDownload = (p: IconProps) => (
  <Svg {...p}>
    <path d="M12 3v12M7 10l5 5 5-5M4 15v6h16v-6" />
  </Svg>
)

export const IconPaneSearch = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="10.5" cy="10.5" r="6.5" />
    <path d="M15.2 15.2L21 21" />
  </Svg>
)

/** 清屏：橡皮擦 + 台面基线，只表达「擦掉本地显示」，与删除/关闭区分。 */
export const IconPaneClear = (p: IconProps) => (
  <Svg {...p}>
    <g transform="rotate(-38 12 12)">
      <rect x="4" y="9.4" width="16" height="6.2" rx="1.8" />
      <path d="M9.6 9.4v6.2" />
    </g>
    <path d="M4.5 20.5h15" />
  </Svg>
)

/** 关闭标签：窗口轮廓 + 关闭叉号，表达「关掉这个标签页」，不是删除会话。 */
export const IconPaneCloseTab = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
    <path d="M3.5 8.5h17" />
    <path d="M10 12l4 4M14 12l-4 4" />
  </Svg>
)

export const IconPaneSplitVertical = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4 5h.01M8 5h.01M16 5h.01M20 5h.01M4 10h.01M8 10h.01M16 10h.01M20 10h.01M4 15h.01M8 15h.01M16 15h.01M20 15h.01M4 20h.01M8 20h.01M16 20h.01M20 20h.01" />
    <path d="M12 3v18" strokeDasharray="2 3" />
  </Svg>
)

export const IconPaneSplitHorizontal = (p: IconProps) => (
  <Svg {...p}>
    <path d="M5 4h.01M10 4h.01M15 4h.01M20 4h.01M5 8h.01M10 8h.01M15 8h.01M20 8h.01M5 16h.01M10 16h.01M15 16h.01M20 16h.01M5 20h.01M10 20h.01M15 20h.01M20 20h.01" />
    <path d="M3 12h18" strokeDasharray="2 3" />
  </Svg>
)

export const IconPaneMaximize = (p: IconProps) => (
  <Svg {...p}>
    <path d="M9 3H3v6M15 3h6v6M21 15v6h-6M9 21H3v-6" />
  </Svg>
)

// 服务器信息侧栏入口：机架/服务器轮廓 + 状态点
export const IconServerInfo = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3" y="4" width="18" height="7" rx="1.5" />
    <rect x="3" y="13" width="18" height="7" rx="1.5" />
    <path d="M7 7.5h.01M7 16.5h.01" />
    <path d="M11 7.5h6M11 16.5h6" />
  </Svg>
)

// 传输任务：上下双箭头（上传/下载），用于工具栏传输入口
export const IconTransfer = (p: IconProps) => (
  <Svg {...p}>
    <path d="M8 3v12M8 15l-3-3M8 15l3-3" />
    <path d="M16 21V9M16 9l-3 3M16 9l3 3" />
  </Svg>
)

// 传输队列预览：列表 + 进度箭头
export const IconTransferPreview = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3" y="4" width="18" height="16" rx="2" />
    <path d="M7 8h6M7 16h4" />
    <path d="M7 12h10M17 12l-2-2m2 2-2 2" />
    <path d="M17 6v3m-1.5-1.5L17 9l1.5-1.5" />
  </Svg>
)

/* ===== 会话右键菜单 ===== */

// 连接：双向箭头
export const IconLink = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4 12h6M14 12h6" />
    <path d="M8 8l-4 4 4 4M16 8l4 4-4 4" />
  </Svg>
)

// 子窗口打开：窗口 + 右上箭头
export const IconWindowOpen = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3" y="5" width="12" height="11" rx="1.5" />
    <path d="M14 10l6-6M15 4h5v5" />
  </Svg>
)

// 重命名：铅笔 + 下划线
export const IconRename = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4 15l9-9 3 3-9 9H4v-3z" />
    <path d="M4 21h16" />
  </Svg>
)

// 刷新：单箭头回转
// Telnet：网络节点（三个圆点用线连成树）
export const IconTelnet = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="5" r="2" />
    <circle cx="6" cy="18" r="2" />
    <circle cx="18" cy="18" r="2" />
    <path d="M12 7v4M12 11H6v5M12 11h6v5" />
  </Svg>
)

// 串口：D-sub 连接器（梯形外框 + 三个引脚）
export const IconSerial = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4 8h16l-2 9H6L4 8z" />
    <path d="M9 12.5v1M12 12.5v1M15 12.5v1" />
  </Svg>
)

export const IconRefresh = (p: IconProps) => (
  <Svg {...p}>
    <path d="M20 12a8 8 0 1 1-2.3-5.7" />
    <path d="M20 4v6h-6" />
  </Svg>
)

// 导出会话：文档 + 向下箭头
export const IconExportSession = (p: IconProps) => (
  <Svg {...p}>
    <path d="M6 3h7l4 4v9H6z" />
    <path d="M13 3v4h4" />
    <path d="M11 13v6M8.5 16.5L11 19l2.5-2.5" />
  </Svg>
)

// 克隆会话：两个叠放窗口
export const IconCloneSession = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3" y="7" width="11" height="12" rx="1.5" />
    <path d="M7 4h11a2 2 0 0 1 2 2v11" />
  </Svg>
)

// 颜色：调色板
export const IconPalette = (p: IconProps) => (
  <Svg {...p}>
    <path d="M12 3a9 9 0 1 0 0 18c1.1 0 2-.9 2-2 0-.6-.2-1-.6-1.4-.4-.4-.6-.8-.6-1.4 0-1.1.9-2 2-2h1.2A4 4 0 0 0 21 10c0-3.9-4-7-9-7z" />
    <circle cx="7.5" cy="10.5" r="1" />
    <circle cx="11" cy="7" r="1" />
    <circle cx="15.5" cy="8.5" r="1" />
  </Svg>
)
