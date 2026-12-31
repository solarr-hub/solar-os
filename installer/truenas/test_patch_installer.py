import importlib.util
import json
import pathlib
import sqlite3
import tempfile
import unittest

SCRIPT = pathlib.Path(__file__).resolve().parent / "patch-truenas-installer.py"
spec = importlib.util.spec_from_file_location("patch_truenas_installer", SCRIPT)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)


SAMPLE_INSTALL_PY = """
async def run_installer(disks, authentication, post_install, sql, callback):
    with tempfile.TemporaryDirectory() as src:
        try:
            params = {
                "authentication_method": authentication,
                "disks": disks,
                "json": True,
                "pool_name": "boot-pool",
                "post_install": post_install,
                "sql": sql,
                "src": src,
            }
            return params
        finally:
            pass
"""

SAMPLE_MENU_PY = """
class InstallerMenu:
    async def run(self, vendor):
        if vendor == "HexOS":
            auth = "admin"
        else:
            auth = "menu"
        return auth
"""


class PatchTrueNASInstallerTests(unittest.TestCase):
    def test_patch_and_execute_sql_against_real_schema(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            pkg = root / "usr" / "lib" / "python3" / "dist-packages" / "truenas_installer"
            pkg.mkdir(parents=True)
            install_py = pkg / "install.py"
            menu_py = pkg / "installer_menu.py"
            install_py.write_text(SAMPLE_INSTALL_PY, encoding="utf-8")
            menu_py.write_text(SAMPLE_MENU_PY, encoding="utf-8")

            # Patch twice to confirm idempotency
            mod.patch_squashfs_root(root)
            mod.patch_squashfs_root(root)

            vendor = json.loads((root / "data" / ".vendor").read_text(encoding="utf-8"))
            self.assertEqual(vendor["name"], "SolarOS")

            menu_txt = menu_py.read_text(encoding="utf-8")
            self.assertIn('vendor in ("HexOS", "SolarOS")', menu_txt)

            install_txt = install_py.read_text(encoding="utf-8")
            self.assertIn("/data/solaros/solaros-boot.sh", install_txt)

            # Verify generated SQL executes cleanly on TrueNAS SCALE 25.04 tasks_initshutdown schema
            conn = sqlite3.connect(":memory:")
            conn.execute(
                """
                CREATE TABLE tasks_initshutdown (
                    id INTEGER PRIMARY KEY,
                    ini_type VARCHAR(15),
                    ini_command VARCHAR(300),
                    ini_script VARCHAR(255),
                    ini_when VARCHAR(15),
                    ini_enabled BOOLEAN,
                    ini_timeout INTEGER,
                    ini_comment VARCHAR(255)
                )
                """
            )
            conn.executescript(mod.SOLAROS_POSTINIT_SQL)
            # Re-run to ensure idempotency (no duplicate rows)
            conn.executescript(mod.SOLAROS_POSTINIT_SQL)
            rows = conn.execute(
                "SELECT ini_type, ini_command, ini_when, ini_enabled, ini_timeout FROM tasks_initshutdown"
            ).fetchall()
            self.assertEqual(
                rows,
                [("command", "/bin/bash /data/solaros/solaros-boot.sh", "postinit", 1, 60)],
            )
            conn.close()


if __name__ == "__main__":
    unittest.main()
