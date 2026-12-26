#!/usr/bin/env python3
# [INPUT]: YiFold 母图、尺寸清单和各平台图标。
# [OUTPUT]: 校验源摘要、文件尺寸、像素和打包格式。
# [POS]: 只读检查浏览器与桌面图标，不改写素材。
# [PROTOCOL]: Update this header on change, then check AGENTS.md
"""核对 YiFold 图标清单与各平台使用的尺寸。"""
import hashlib
import json
from pathlib import Path

from PIL import Image

root = Path(__file__).resolve().parents[1]
manifest = json.loads((root / "studio/branding/icon-manifest.json").read_text())
assert manifest["brand"] == "YiFold"
assert manifest["source"] == "studio/branding/yifold.png"
source = root / manifest["source"]
assert hashlib.sha256(source.read_bytes()).hexdigest() == manifest["source_sha256"]
sizes = {16, 32, 48, 64, 128, 256, 512, 1024}
assert set(map(int, manifest["sizes"])) == sizes
for size in sorted(sizes):
    item = manifest["sizes"][str(size)]
    assert item["path"] == f"studio/frontend/public/icons/yifold-icon-{size}.png"
    path = root / item["path"]
    assert hashlib.sha256(path.read_bytes()).hexdigest() == item["sha256"], path
    with Image.open(path) as image:
        assert image.size == (size, size), path
        image.verify()

master = (root / manifest["sizes"]["1024"]["path"]).read_bytes()
for name in ("appicon.png", "appicon.icon/Assets/yifold_icon.png", "darwin/dmg-file-icon.png"):
    assert (root / "studio/build" / name).read_bytes() == master, name
for name in ("icons.icns", "dmg-file-icon.icns"):
    with Image.open(root / "studio/build/darwin" / name) as image:
        assert image.format == "ICNS"
        assert image.size == (1024, 1024)
        with Image.open(root / "studio/build/appicon.png") as expected:
            assert image.convert("RGBA").tobytes() == expected.convert("RGBA").tobytes()
with Image.open(root / "studio/frontend/public/favicon.ico") as image:
    assert image.format == "ICO"
    for size in (16, 32, 48, 64, 128, 256):
        with Image.open(root / manifest["sizes"][str(size)]["path"]) as expected:
            assert image.ico.getimage((size, size)).convert("RGBA").tobytes() == expected.convert("RGBA").tobytes()
print("YiFold PNG, ICO, ICNS OK")
