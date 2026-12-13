#!/usr/bin/env python3
"""Build the fnOS FPK archive from the checked-in fpk directory."""

from __future__ import annotations

import shutil
import subprocess
import sys
import tarfile
from pathlib import Path


PROJECT_ROOT = Path(__file__).resolve().parent.parent
FPK_ROOT = PROJECT_ROOT / "fpk"
APP_ROOT = FPK_ROOT / "app"
OUTPUT_DIR = PROJECT_ROOT / "dist"
TEMP_ROOT = PROJECT_ROOT / ".tmp" / "fpk-build"

EXECUTABLE_APP_FILES = {
    "serverctl",
    "server/restic-amd64",
    "server/restic-arm64",
    "server/restic-backup-amd64",
    "server/restic-backup-arm64",
}


def archive_mode(relative_path: Path, *, executable: bool = False) -> int:
    normalized = relative_path.as_posix()
    if executable or normalized in EXECUTABLE_APP_FILES:
        return 0o755
    return 0o644


def add_tree(
    archive: tarfile.TarFile,
    root: Path,
    *,
    executable_root: Path | None = None,
    archive_prefix: Path | None = None,
) -> None:
    if archive_prefix is not None:
        info = archive.gettarinfo(str(root), arcname=archive_prefix.as_posix())
        info.mode = 0o755
        archive.addfile(info)

    for path in sorted(root.rglob("*")):
        relative_path = path.relative_to(root)
        archive_path = (
            archive_prefix / relative_path
            if archive_prefix is not None
            else relative_path
        )
        mode = 0o755 if path.is_dir() else archive_mode(relative_path)
        if executable_root is not None and path.is_file():
            mode = 0o755
        info = archive.gettarinfo(str(path), arcname=archive_path.as_posix())
        info.mode = mode
        if path.is_file():
            with path.open("rb") as source:
                archive.addfile(info, source)
        else:
            archive.addfile(info)


def verify_versions() -> None:
    checker = Path(__file__).with_name("check-version.py")
    result = subprocess.run([sys.executable, str(checker)], check=False)
    if result.returncode != 0:
        raise SystemExit("版本校验未通过，已停止打包。")


def build() -> Path:
    verify_versions()
    manifest = (FPK_ROOT / "manifest").read_text(encoding="utf-8")
    appname = next(
        line.split("=", 1)[1].strip()
        for line in manifest.splitlines()
        if line.startswith("appname=")
    )
    version = next(
        line.split("=", 1)[1].strip()
        for line in manifest.splitlines()
        if line.startswith("version=")
    )
    output = OUTPUT_DIR / f"{appname}_{version}.fpk"

    if TEMP_ROOT.exists():
        shutil.rmtree(TEMP_ROOT)
    TEMP_ROOT.mkdir(parents=True)
    app_tgz = TEMP_ROOT / "app.tgz"
    OUTPUT_DIR.mkdir(exist_ok=True)

    with tarfile.open(app_tgz, "w:gz", format=tarfile.PAX_FORMAT) as app_archive:
        add_tree(app_archive, APP_ROOT)

    with tarfile.open(output, "w:gz", format=tarfile.PAX_FORMAT) as package:
        app_info = package.gettarinfo(str(app_tgz), arcname="app.tgz")
        app_info.mode = 0o644
        with app_tgz.open("rb") as source:
            package.addfile(app_info, source)

        add_tree(
            package,
            FPK_ROOT / "cmd",
            executable_root=FPK_ROOT / "cmd",
            archive_prefix=Path("cmd"),
        )
        add_tree(package, FPK_ROOT / "config", archive_prefix=Path("config"))

        for name in ("ICON.PNG", "ICON_256.PNG", "manifest"):
            source_path = FPK_ROOT / name
            info = package.gettarinfo(str(source_path), arcname=name)
            info.mode = 0o644
            with source_path.open("rb") as source:
                package.addfile(info, source)

        add_tree(package, FPK_ROOT / "wizard", archive_prefix=Path("wizard"))

    shutil.rmtree(TEMP_ROOT)
    return output


if __name__ == "__main__":
    print(build())
