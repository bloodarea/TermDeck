"""生成 README 顶部 Banner（1600x800）。

输入：assets/logo/termdeck-logo-light-1024.png
      docs/assets/screenshots/terminal.png（当前版本真实运行界面）
输出：docs/assets/readme-banner.png

注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
雷点：
  1. 截图必须来自当前版本的真实界面，换版本后重跑本脚本，不要留着旧图。
  2. 标签（chips）的半透明填充必须画在独立图层再合成；直接在 RGBA 画布上画会把该区域压成透明。
  3. 左侧文字块按内容高度整体垂直居中，硬编码坐标会随字号变化错位。
"""
import os

from PIL import Image, ImageDraw, ImageFilter, ImageFont

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
W, H = 1600, 800
OUT = os.path.join(ROOT, 'docs', 'assets', 'readme-banner.png')
SHOT = os.path.join(ROOT, 'docs', 'assets', 'screenshots', 'terminal.png')

FONT_LATIN = 'C:/Windows/Fonts/segoeui.ttf'
FONT_LATIN_B = 'C:/Windows/Fonts/segoeuib.ttf'

BG_TOP = (16, 17, 19)
BG_BOTTOM = (26, 30, 36)
TEXT = (255, 255, 255)
TEXT_DIM = (168, 176, 188)
ACCENT = (38, 150, 255)


def vertical_gradient(size, top, bottom):
    w, h = size
    base = Image.new('RGB', (1, h))
    px = base.load()
    for y in range(h):
        t = y / max(h - 1, 1)
        px[0, y] = tuple(round(top[i] + (bottom[i] - top[i]) * t) for i in range(3))
    return base.resize((w, h), Image.BILINEAR)


def rounded(img, radius):
    mask = Image.new('L', img.size, 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, img.size[0] - 1, img.size[1] - 1], radius=radius, fill=255)
    out = img.convert('RGBA')
    out.putalpha(mask)
    return out


def main():
    canvas = vertical_gradient((W, H), BG_TOP, BG_BOTTOM).convert('RGBA')

    # 极淡的主色光晕，避免大块纯色发闷
    glow = Image.new('RGBA', (W, H), (0, 0, 0, 0))
    ImageDraw.Draw(glow).ellipse([560, -320, 1500, 620], fill=ACCENT + (26,))
    canvas = Image.alpha_composite(canvas, glow.filter(ImageFilter.GaussianBlur(120)))

    # ---- 右侧真实界面卡片 ----
    shot = Image.open(SHOT).convert('RGB')
    card_w = 760
    card_h = round(shot.size[1] * card_w / shot.size[0])
    card = rounded(shot.resize((card_w, card_h), Image.LANCZOS), 12)
    card_x, card_y = W - card_w - 72, (H - card_h) // 2

    shadow = Image.new('RGBA', (W, H), (0, 0, 0, 0))
    ImageDraw.Draw(shadow).rounded_rectangle(
        [card_x - 6, card_y - 6, card_x + card_w + 6, card_y + card_h + 10],
        radius=16, fill=(0, 0, 0, 150))
    canvas = Image.alpha_composite(canvas, shadow.filter(ImageFilter.GaussianBlur(22)))
    canvas.alpha_composite(card, (card_x, card_y))
    draw = ImageDraw.Draw(canvas)
    draw.rounded_rectangle([card_x, card_y, card_x + card_w - 1, card_y + card_h - 1],
                           radius=12, outline=(255, 255, 255, 38), width=1)

    # ---- 左侧文字区（整体垂直居中）----
    logo = Image.open(os.path.join(ROOT, 'assets', 'logo', 'termdeck-logo-light-1024.png')).convert('RGBA')
    logo_size = 96
    logo = logo.resize((logo_size, logo_size), Image.LANCZOS)

    f_title = ImageFont.truetype(FONT_LATIN_B, 86)
    f_tag = ImageFont.truetype(FONT_LATIN, 27)
    f_chip = ImageFont.truetype(FONT_LATIN, 19)

    logo_x = 104
    gap_logo_title = 34
    title_h = 112
    tag_h = 40
    chip_h = 38

    block_h = logo_size + gap_logo_title + title_h + tag_h + chip_h
    logo_y = (H - block_h) // 2
    title_y = logo_y + logo_size + gap_logo_title
    tag_y = title_y + title_h
    chip_y = tag_y + tag_h

    canvas.alpha_composite(logo, (logo_x, logo_y))
    draw = ImageDraw.Draw(canvas)
    draw.text((logo_x, title_y), 'TermDeck', font=f_title, fill=TEXT)
    draw.text((logo_x + 4, tag_y), 'Your SSH workspace, in the browser.', font=f_tag, fill=TEXT_DIM)

    chips = ['Web terminal', 'SFTP', 'Server monitor', 'No install']
    overlay = Image.new('RGBA', (W, H), (0, 0, 0, 0))
    od = ImageDraw.Draw(overlay)
    cx = logo_x + 4
    for text in chips:
        bbox = od.textbbox((0, 0), text, font=f_chip)
        w = bbox[2] - bbox[0] + 30
        od.rounded_rectangle([cx, chip_y, cx + w, chip_y + chip_h], radius=chip_h // 2,
                             fill=(255, 255, 255, 14), outline=(255, 255, 255, 40), width=1)
        od.text((cx + 15, chip_y + 9), text, font=f_chip, fill=(216, 222, 232))
        cx += w + 12
    canvas = Image.alpha_composite(canvas, overlay)

    canvas.convert('RGB').save(OUT, quality=95)
    print('written', OUT, Image.open(OUT).size)


if __name__ == '__main__':
    main()