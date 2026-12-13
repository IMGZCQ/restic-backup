#!/usr/bin/env python3
"""校验应用内版本与 FPK/MPK 清单版本一致，避免应用中心与页面显示不同版本。"""

from __future__ import annotations

import json
import re
import sys
from pathlib import Path


PROJECT_ROOT = Path(__file__).resolve().parent.parent
APP_VERSION_PATTERN = re.compile(r'const appVersion = "([^"]+)"')


def manifest_value(path: Path, key: str) -> str:
    for line in path.read_text(encoding="utf-8").splitlines():
        if line.startswith(f"{key}="):
            return line.split("=", 1)[1].strip()
    raise SystemExit(f"{path} 缺少 {key} 字段")


def package_version(path: Path) -> str:
    return str(json.loads(path.read_text(encoding="utf-8"))["version"])


def collect_versions() -> dict[str, str]:
    bridge_source = (PROJECT_ROOT / "bridge" / "main.go").read_text(encoding="utf-8")
    match = APP_VERSION_PATTERN.search(bridge_source)
    if match is None:
        raise SystemExit("bridge/main.go 中找不到 appVersion")

    versions = {
        "bridge/main.go": match.group(1),
        "fpk/manifest": manifest_value(PROJECT_ROOT / "fpk" / "manifest", "version"),
        "web/package.json": package_version(PROJECT_ROOT / "web" / "package.json"),
        "web/package-lock.json": package_version(PROJECT_ROOT / "web" / "package-lock.json"),
    }
    stage_manifest = PROJECT_ROOT / "stage" / "manifest.json"
    if stage_manifest.exists():
        versions["stage/manifest.json"] = package_version(stage_manifest)
    return versions


def main(argv: list[str]) -> int:
    versions = collect_versions()
    expected = versions["bridge/main.go"]
    mismatch = False
    print(f"应用内版本（bridge/main.go appVersion）= {expected}")
    for name, value in versions.items():
        ok = value == expected
        mismatch = mismatch or not ok
        print(f"  [{'OK' if ok else 'MISMATCH'}] {name} = {value}")

    if "--require-stage" in argv and "stage/manifest.json" not in versions:
        print("缺少 stage/manifest.json，MPK 暂存目录尚未准备。", file=sys.stderr)
        return 1
    if mismatch:
        print("版本不一致，请先把以上文件统一到同一版本再打包。", file=sys.stderr)
        return 1
    print("版本校验通过。")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
