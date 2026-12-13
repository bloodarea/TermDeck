# Logo 资产

用户提供的两套 TermDeck Logo 设计稿，以及由此派生的各尺寸资源。

## 源文件

| 文件 | 说明 |
| --- | --- |
| `source/termdeck-logo-dark-source.png` | 深色底版，1254×1254，圆角外为纯黑 |
| `source/termdeck-logo-light-source.png` | 白色底版，1254×1254，圆角外为纯黑 |
| `termdeck-logo-dark-1024.png` | 派生归档大图（已抠透明圆角） |
| `termdeck-logo-light-1024.png` | 同上 |

源文件不入版本库（见 `.gitignore`）。派生尺寸由 `scripts/gen-logo-assets.py` 生成。

## 主题与图片的映射（重要）

用户明确要求**交叉映射**，不是同名对应：

| 页面主题 | 使用的 Logo | 原因 |
| --- | --- | --- |
| 深色主题 | **白底版**（`logo-light-*`） | 白色图标在深色背景上对比度足够 |
| 浅色主题 | **深底版**（`logo-dark-*`） | 深色图标在浅色背景上对比度足够 |

实现位置：`web/src/components/Logo.tsx` 的 `LIGHT_SET` / `DARK_SET` 交叉选择，
以及 `web/src/lib/theme.ts` 中 favicon 的交叉切换。两处必须保持一致。

## 抠图原理

源图圆角外部是**纯黑**而非透明。不能按固定比例画圆角遮罩——实测源图的圆角半径与
视觉比例不符，按比例猜会残留黑角。

正确做法（`scripts/gen-logo-assets.py` 已实现）：从四角对近黑像素做**泛洪填充**，
得到精确的外部区域，再把该区域 alpha 置 0。泛洪限定在近黑像素（阈值 14），
因此 logo 内部的深色区域（如终端屏幕）不会被误伤。

## 尺寸

| 尺寸 | 用途 |
| --- | --- |
| 64×64 | 标题栏（24px 显示）、favicon |
| 128×128 | 中等尺寸 |
| 256×256 | 首页品牌区（66px 显示，保证高 DPI 清晰） |

新增尺寸需同时修改脚本与 `Logo.tsx` 的 `LogoSize` 类型。
