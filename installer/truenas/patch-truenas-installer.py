#!/usr/bin/env python3
"""Patch an extracted TrueNAS SCALE live/filesystem.squashfs root for SolarOS.

Applies strictly verified, minimal hooks to upstream truenas_installer:
  1. Writes /data/.vendor = {"name": "SolarOS"} (copied to installed /data by truenas_install).
  2. Updates truenas_installer/installer_menu.py so SolarOS always prompts for truenas_admin
     password during install (guaranteeing a local FULL_ADMIN user on first boot).
  3. Updates truenas_installer/install.py so every installation appends an idempotent SQL insert
     into TrueNAS's official tasks_initshutdown table, launching /data/solaros/solaros-boot.sh
     on POSTINIT across all reboots and TrueNAS OS upgrades.
"""

from __future__ import annotations

import ast
import json
import pathlib
import re
import sys

SOLAROS_POSTINIT_CMD = "/bin/bash /data/solaros/solaros-boot.sh"
SOLAROS_POSTINIT_SQL = (
    f"DELETE FROM tasks_initshutdown WHERE ini_command = '{SOLAROS_POSTINIT_CMD}' "
    "OR ini_script = '/data/solaros/solaros-boot.sh';\n"
    "INSERT INTO tasks_initshutdown "
    "(ini_type, ini_command, ini_script, ini_when, ini_enabled, ini_timeout, ini_comment) "
    f"VALUES ('command', '{SOLAROS_POSTINIT_CMD}', '', 'postinit', 1, 60, "
    "'SolarOS Command Deck & Auto-Bootstrap');\n"
)


def patch_installer_menu(path: pathlib.Path) -> None:
    text = path.read_text(encoding="utf-8")
    if 'vendor in ("HexOS", "SolarOS")' in text:
        return
    anchor = 'if vendor == "HexOS":'
    if anchor not in text:
        raise RuntimeError(f"Expected anchor {anchor!r} not found in {path}")
    updated = text.replace(anchor, 'if vendor in ("HexOS", "SolarOS"):', 1)
    ast.parse(updated, filename=str(path))
    path.write_text(updated, encoding="utf-8")


def patch_install_py(path: pathlib.Path) -> None:
    text = path.read_text(encoding="utf-8")
    if "/data/solaros/solaros-boot.sh" in text:
        return
    pattern = re.compile(r'("sql"\s*:\s*)sql,')
    updated, count = pattern.subn(
        lambda m: f'{m.group(1)}((sql or "") + "\\n" + {SOLAROS_POSTINIT_SQL!r}).strip(),',
        text,
        count=1,
    )
    if count != 1:
        raise RuntimeError(f"Expected '\"sql\": sql,' anchor not found in {path}")
    ast.parse(updated, filename=str(path))
    path.write_text(updated, encoding="utf-8")


def patch_squashfs_root(root: pathlib.Path) -> tuple[pathlib.Path, pathlib.Path]:
    data_dir = root / "data"
    data_dir.mkdir(parents=True, exist_ok=True)
    vendor_file = data_dir / ".vendor"
    vendor_file.write_text(json.dumps({"name": "SolarOS"}) + "\n", encoding="utf-8")

    install_candidates = list(root.glob("usr/**/truenas_installer/install.py"))
    menu_candidates = list(root.glob("usr/**/truenas_installer/installer_menu.py"))

    if not install_candidates:
        raise RuntimeError(f"Could not find truenas_installer/install.py under {root}/usr")
    if not menu_candidates:
        raise RuntimeError(f"Could not find truenas_installer/installer_menu.py under {root}/usr")

    install_py = install_candidates[0]
    menu_py = menu_candidates[0]

    patch_install_py(install_py)
    patch_installer_menu(menu_py)
    return install_py, menu_py


def main() -> int:
    if len(sys.argv) != 2:
        print("Usage: patch-truenas-installer.py <extracted-squashfs-root>", file=sys.stderr)
        return 2
    root = pathlib.Path(sys.argv[1]).resolve()
    install_py, menu_py = patch_squashfs_root(root)
    print(f"Patched TrueNAS installer cleanly:\n  - {root / 'data' / '.vendor'}\n  - {install_py}\n  - {menu_py}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
