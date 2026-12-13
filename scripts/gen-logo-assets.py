"""
TermDeck Logo 资产生成脚本。

输入：assets/logo/source/termdeck-logo-{dark,light}-source.png（1254x1254，RGB，圆角外为纯黑）
输出：
  - web/public/favicon-{dark,light}.png                      64x64   浏览器标签页
  - web/src/assets/logo/logo-{dark,light}-{64,128,256}.png             界面内使用（透明圆角）
  - assets/logo/termdeck-logo-{dark,light}-1024.png                   归档大图

注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
雷点：
  1. 源图圆角外是**纯黑**而非透明。不能按固定半径画遮罩猜测——实测圆角半径与视觉比例不符，
     会残留黑角。必须用「从四角泛洪填充黑色区域」的方式精确得到外部区域，再抠成透明。
  2. 泛洪只从四角出发并限定在近黑像素上，因此图形内部的深色区域（如终端屏幕）不受影响。
  3. 边缘做 1px 羽化，避免缩放后出现锯齿硬边。
"""
import os
from collections import deque

from PIL import Image, ImageFilter

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SRC_DIR = os.path.join(ROOT, 'assets', 'logo', 'source')
OUT_ARCHIVE = os.path.join(ROOT, 'assets', 'logo')
OUT_WEB = os.path.join(ROOT, 'web', 'src', 'assets', 'logo')
OUT_PUBLIC = os.path.join(ROOT, 'web', 'public')

# 近黑判定阈值：logo 本体最暗的背景约 (40,57,80)，远高于此阈值
BLACK_MAX = 14


def build_exterior_mask(img: Image.Image) -> Image.Image:
    """从四角泛洪，得到「圆角外部」的布尔掩码（255 = 外部）。"""
    w, h = img.size
    px = img.load()

    def near_black(x: int, y: int) -> bool:
        r, g, b = px[x, y][:3]
        return r <= BLACK_MAX and g <= BLACK_MAX and b <= BLACK_MAX

    exterior = bytearray(w * h)  # 0/1
    queue = deque()

    for seed in ((0, 0), (w - 1, 0), (0, h - 1), (w - 1, h - 1)):
        sx, sy = seed
        if near_black(sx, sy) and not exterior[sy * w + sx]:
            exterior[sy * w + sx] = 1
            queue.append((sx, sy))

    while queue:
        x, y = queue.popleft()
        for nx, ny in ((x + 1, y), (x - 1, y), (x, y + 1), (x, y - 1)):
            if 0 <= nx < w and 0 <= ny < h and not exterior[ny * w + nx] and near_black(nx, ny):
                exterior[ny * w + nx] = 1
                queue.append((nx, ny))

    mask = Image.new('L', (w, h), 0)
    mp = mask.load()
    for y in range(h):
        base = y * w
        for x in range(w):
            if exterior[base + x]:
                mp[x, y] = 255
    return mask


def make_transparent(img: Image.Image) -> Image.Image:
    """把圆角外部抠成透明，并对边缘做轻微羽化。"""
    exterior = build_exterior_mask(img)
    # 轻微模糊让边缘平滑；外部仍保持接近全透明
    feather = exterior.filter(ImageFilter.GaussianBlur(1.2))

    rgba = img.convert('RGBA')
    alpha = rgba.getchannel('A')
    inv = feather.point(lambda v: 255 - v)  # 内部=255，外部≈0
    alpha = Image.composite(alpha, Image.new('L', rgba.size, 0), inv.point(lambda v: 255 if v > 127 else v * 2))
    # 直接相乘更稳妥：alpha = 原alpha * (1 - 外部)
    alpha = Image.new('L', rgba.size, 0)
    ap = alpha.load()
    fp = feather.load()
    for y in range(rgba.size[1]):
        for x in range(rgba.size[0]):
            ap[x, y] = 255 - fp[x, y]
    rgba.putalpha(alpha)
    return rgba


def main() -> None:
    for theme in ('dark', 'light'):
        src_path = os.path.join(SRC_DIR, f'termdeck-logo-{theme}-source.png')
        if not os.path.exists(src_path):
            raise SystemExit(f'缺少源文件：{src_path}')

        base = make_transparent(Image.open(src_path).convert('RGB'))

        base.resize((1024, 1024), Image.LANCZOS).save(
            os.path.join(OUT_ARCHIVE, f'termdeck-logo-{theme}-1024.png'), 'PNG', optimize=True
        )

        for size in (64, 128, 256):
            base.resize((size, size), Image.LANCZOS).save(
                os.path.join(OUT_WEB, f'logo-{theme}-{size}.png'), 'PNG', optimize=True
            )

        base.resize((64, 64), Image.LANCZOS).save(
            os.path.join(OUT_PUBLIC, f'favicon-{theme}.png'), 'PNG', optimize=True
        )

        print(f'[{theme}] 生成完成')


if __name__ == '__main__':
    main()
