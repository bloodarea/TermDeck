// Logo 组件：按当前主题切换设计稿，多尺寸按需加载。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 主题与图片是**交叉**映射（用户明确要求）：深色主题用白底版，浅色主题用深底版，
//     这样 logo 在页面背景上始终有足够对比度。不要想当然改成同名对应。
//  2. 两套图必须成对存在，缺一会导致另一主题下空白。
//  3. 尺寸只允许 64/128/256，新增尺寸要同步跑 scripts/gen-logo-assets.py。
import dark64 from '../assets/logo/logo-dark-64.png'
import dark128 from '../assets/logo/logo-dark-128.png'
import dark256 from '../assets/logo/logo-dark-256.png'
import light64 from '../assets/logo/logo-light-64.png'
import light128 from '../assets/logo/logo-light-128.png'
import light256 from '../assets/logo/logo-light-256.png'
import { useTheme } from '../lib/theme'

const DARK_SET = { 64: dark64, 128: dark128, 256: dark256 } as const
const LIGHT_SET = { 64: light64, 128: light128, 256: light256 } as const

export type LogoSize = keyof typeof DARK_SET

interface LogoProps {
  size?: number
  /** 从哪一档源图取，默认按显示尺寸自动选 */
  source?: LogoSize
  className?: string
  alt?: string
  testId?: string
}

function pickSource(size: number): LogoSize {
  if (size <= 64) return 64
  if (size <= 128) return 128
  return 256
}

export default function Logo({
  size = 24,
  source,
  className = 'app-logo',
  alt = 'TermDeck',
  testId = 'titlebar-logo',
}: LogoProps) {
  const theme = useTheme((s) => s.theme)
  // 交叉映射：深色主题 → 白底图标；浅色主题 → 深底图标
  const set = theme === 'dark' ? LIGHT_SET : DARK_SET
  const src = set[source ?? pickSource(size)]

  return (
    <img
      className={className}
      src={src}
      width={size}
      height={size}
      alt={alt}
      data-testid={testId}
      draggable={false}
    />
  )
}
