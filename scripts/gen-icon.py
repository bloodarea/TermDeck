"""把 Logo 转成 Windows 应用图标（.ico，多尺寸）。

输入：assets/logo/termdeck-logo-light-1024.png（白底圆角版，Windows 任务栏与资源管理器里辨识度更高）
输出：assets/logo/termdeck.ico

注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
雷点：
  1. 必须包含 16/24/32/48/256 多档尺寸，Windows 在不同视图下会挑不同尺寸，缺档会糊。
  2. 源图已是透明圆角；不要再次裁剪或加白底，否则小尺寸会出现灰边。
  3. .ico 生成后需要重新生成 cmd/termdeck/rsrc_windows_amd64.syso 才会进到 exe 里。
"""
import os
import struct

from PIL import Image

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SRC = os.path.join(ROOT, 'assets', 'logo', 'termdeck-logo-light-1024.png')
OUT = os.path.join(ROOT, 'assets', 'logo', 'termdeck.ico')
SIZES = [(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)]


def main():
    src = Image.open(SRC).convert('RGBA')
    # 用 256 档作为基准交给 PIL，由 sizes 参数生成全部档位。
    base = src.resize((256, 256), Image.LANCZOS)
    base.save(OUT, format='ICO', sizes=SIZES)
    got = ico_entries(OUT)
    print('written', OUT, 'entries:', got)
    missing = [s for s in SIZES if s not in got]
    if missing:
        raise SystemExit(f'ICO 尺寸不全，缺少 {missing}')


def ico_entries(path):
    """直接解析 ICO 目录：PIL 的 n_frames 对 ICO 不可靠，会误报单帧。"""
    blob = open(path, 'rb').read()
    _, _, count = struct.unpack('<HHH', blob[:6])
    sizes = []
    for i in range(count):
        off = 6 + i * 16
        w, h = struct.unpack('<BB', blob[off:off + 2])
        sizes.append((w or 256, h or 256))
    return sizes


def _iter_frames(path):
    ico = Image.open(path)
    n = getattr(ico, 'n_frames', 1)
    for i in range(n):
        ico.seek(i)
        yield ico.copy()


if __name__ == '__main__':
    main()