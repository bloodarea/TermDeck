// 文件工作区工具栏的原创矢量图标。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
const blue = '#1884cd', green = '#36ae49', dark = '#515961'
const icons = {
  sites: <><path fill="#94a9bb" d="M2 2h8v15H2zm12 0h8v15h-8z"/><path stroke="white" d="M4 5h4M4 8h4m8-3h4m-4 3h4"/><path stroke={dark} d="M6 17v4h12v-4M2 21h20"/><circle cx="12" cy="21" r="2" fill={green}/></>,
  log: <><path fill="white" stroke="#8294ae" d="M4 2h16v20H4z"/><path stroke={blue} d="M7 6h8M7 14h10"/><path stroke={green} d="M7 10h10M7 18h6"/></>,
  local: <><rect x="1" y="3" width="22" height="18" fill="#eee" stroke="#92a1ae"/><path fill={green} d="M2 4h10v7H2z"/><path stroke="#aaa" d="M12 4v16M2 12h20"/></>,
  queue: <><path fill={green} d="M1 5h15V1l7 6-7 6V9H1z"/><path fill={blue} d="M23 15H8v-4l-7 6 7 6v-4h15z"/></>,
  refresh: <><path stroke={blue} strokeWidth="4" d="M3 14A9 9 0 0 1 19 6"/><path fill={blue} d="M22 1v9h-9z"/><path stroke={green} strokeWidth="4" d="M21 10A9 9 0 0 1 5 18"/><path fill={green} d="M2 23v-9h9z"/></>,
  process: <><path fill={green} d="M1 6l4-5 4 5H6v16H3V6z"/><path fill={blue} d="M7 18l4 5 4-5h-3V2H9v16z"/><path stroke={dark} strokeWidth="3" d="M19 3v11m-5-5h10m-9-4 8 8m-8 0 8-8"/><circle cx="19" cy="9" r="2.5" fill="white" stroke={dark}/></>,
  stop: <><circle cx="12" cy="12" r="10.5" fill="#484848"/><path stroke="white" strokeWidth="2.6" d="m8 8 8 8m0-8-8 8"/></>,
  filter: <><rect x="2" y="3" width="20" height="18" fill="white" stroke="#aaa"/><path stroke={dark} d="M2 6h20M12 7v14"/><path stroke={blue} d="M3 10h18"/><path stroke={green} d="M3 14h18"/><path stroke="#e6a121" d="M3 18h18"/></>,
  compare: <><path stroke={green} d="M3 3h9M2 19h9"/><path stroke="#e88c22" d="M14 3h8M14 19h8"/><path stroke={dark} strokeWidth="3" d="m14 14 8 8"/><circle cx="10" cy="10" r="7" fill="#eaf6ff" stroke={dark}/><path stroke={blue} d="M5 9h10M5 12h7"/></>,
  sync: <><path stroke={blue} strokeWidth="3" d="M2 12a9 9 0 0 1 16-6"/><path fill={blue} d="M21 1v9h-9z"/><path stroke={green} strokeWidth="3" d="M22 12a9 9 0 0 1-16 6"/><path fill={green} d="M3 23v-9h9z"/></>,
  search: <><path fill={dark} d="M1 16 6 3h4l1 5h2l1-5h4l5 13z"/><g fill="#ffbd39" stroke={dark} strokeWidth="2"><circle cx="6" cy="16" r="5"/><circle cx="18" cy="16" r="5"/></g></>,
  upload: <path stroke={green} strokeWidth="2.6" d="M12 17V3m-7 7 7-7 7 7M3 16v5h18v-5"/>,
  download: <path stroke={blue} strokeWidth="2.6" d="M12 2v14m-7-7 7 7 7-7M3 16v5h18v-5"/>,
  parameter: <>
    <path stroke={blue} strokeWidth="1.6" d="M2 7h12M2 17h12" />
    <path fill="#eaf6ff" stroke={dark} strokeWidth="1.6" d="M7 4.6a2.4 2.4 0 1 0 0 4.8 2.4 2.4 0 0 0 0-4.8Zm6 11.6a2.4 2.4 0 1 0 0 4.8 2.4 2.4 0 0 0 0-4.8Z" />
    <path stroke={green} strokeWidth="2" d="M20 3v18m-2.7-15.3L20 3l2.7 2.7m-5.4 12.6L20 21l2.7-2.7" />
  </>,
}
export type ToolName = keyof typeof icons | 'remote' | 'disconnect' | 'reconnect'
export default function ToolIcon({ name }: { name: ToolName }) {
  return <svg width="21" height="21" viewBox="0 0 24 24" fill="none" strokeWidth="1.5" aria-hidden="true">
    {name === 'remote' ? <g transform="translate(24 0) scale(-1 1)">{icons.local}<path fill={blue} d="M2 4h10v7H2z"/></g> :
      name === 'disconnect' || name === 'reconnect' ? <><path fill="white" stroke="#aaa" d="M2 2h15v20H2z"/><path stroke={blue} d="M5 6h8M5 10h6"/>{name === 'disconnect' ? <path stroke={dark} strokeWidth="3" d="m13 13 9 9m-9 0 9-9"/> : <path stroke={green} strokeWidth="3" d="m10 16 5 5 8-10"/>}</> : icons[name]}
  </svg>
}
