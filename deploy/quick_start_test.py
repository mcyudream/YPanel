"""隔离执行真实安装脚本；下载、systemd 与目标目录均使用临时替身。

python3 -B -m unittest discover -s deploy -p 'quick_start_test.py' -v
可选 YPANEL_TEST_AGENT_BIN=/path/to/ypagent 验证真实 agent 的安装后配对。
"""

import hashlib
import http.server
import io
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile
import threading
import unittest


SCRIPT = Path(__file__).with_name("quick_start.sh")


class NodeInstallTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="ypanel-install-test-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        for name in ("opt", "etc/systemd/system", "usr/local/bin", "var/log", "tmp", "commands"):
            (self.root / name).mkdir(parents=True, exist_ok=True)
        source = SCRIPT.read_text()
        paths = ("/opt/ypanel", "/opt/ypagent", "/etc/ypanel", "/etc/systemd/system", "/usr/local/bin", "/var/log", "/tmp/ypanel-install")
        source = re.sub("|".join(re.escape(path) for path in paths), lambda m: str(self.root) + m.group(0), source)
        self.script = self.root / "install.sh"
        self.script.write_text(source)
        self.env = dict(os.environ, PATH=str(self.root / "commands") + os.pathsep + os.environ["PATH"],
                        TEST_ROOT=str(self.root), TEST_AGENT_KIND="modern")
        for key in ("YPANEL_CORE_URL", "YPANEL_PAIR_CODE", "YPANEL_NODE_NAME", "YPANEL_AGENT_DATA", "YPANEL_AGENT_TOKEN"):
            self.env.pop(key, None)
        self.command("id", 'print("0")')
        self.command("uname", 'print("x86_64")')
        self.command("sleep", 'import time; time.sleep(0.03)')
        self.command("systemctl", '''
import os, sys
from pathlib import Path
root = Path(os.environ["TEST_ROOT"])
args = sys.argv[1:]
with (root / "systemctl.log").open("a") as f: f.write(" ".join(args) + "\\n")
state = root / "active"
if args[0] == "is-active": sys.exit(0 if state.exists() else 3)
if args[0] == "restart":
    if os.environ.get("TEST_START_FAIL"): sys.exit(1)
    state.touch()
if args[0] == "cat": sys.exit(0 if (root / "etc/systemd/system/ypagent.service").exists() else 1)
''')
        self.command("curl", '''
import os, shutil, sys
from pathlib import Path
args = sys.argv[1:]
target = args[args.index("-o") + 1]
filename = "sha256sums.txt" if "sha256sums.txt" in args[-1] else "ypanel-linux-amd64.tar.gz"
shutil.copyfile(Path(os.environ["TEST_ROOT"]) / filename, target)
''')
        self.package(self.fake_agent())

    def command(self, name, source):
        path = self.root / "commands" / name
        path.write_text(f"#!{sys.executable}\n" + source)
        path.chmod(0o755)

    def fake_agent(self):
        return (f"#!{sys.executable}\n" + '''
import json, os, sys, time
from pathlib import Path
args = sys.argv[1:]
root = Path(os.environ["TEST_ROOT"])
kind = os.environ["TEST_AGENT_KIND"]
if args == ["-h"]:
    print("-core -code -data -name" + (" -pair-only" if kind != "legacy" else ""))
    sys.exit(0)
if args == ["help"]:
    if kind == "modern": print("ypagent pair")
    sys.exit(0)
if os.environ.get("YPANEL_AGENT_TOKEN"): sys.exit("未清理手工 PSK 环境变量")
with (root / "pair-count").open("a") as f: f.write("pair\\n")
if os.environ.get("TEST_PAIR_FAIL"):
    print("配对失败：测试配对码已过期", file=sys.stderr)
    sys.exit(1)
if kind == "false-success": sys.exit(0)
data = Path(args[args.index("-data") + 1])
data.mkdir(parents=True, exist_ok=True)
target = data / "agent.json"
if kind == "save-warning":
    target.write_text('{"coreUrl":')
    print("凭据落盘失败（重启需重新配对）")
    sys.exit(0)
target.write_text(json.dumps({"coreUrl": "http://core.test", "name": "node-test", "token": "fixture-token"}))
target.chmod(0o600)
if kind == "legacy": time.sleep(30)
''').encode()

    def package(self, agent):
        archive = self.root / "ypanel-linux-amd64.tar.gz"
        with tarfile.open(archive, "w:gz") as tar:
            entry = tarfile.TarInfo("ypagent")
            entry.mode, entry.size = 0o755, len(agent)
            tar.addfile(entry, io.BytesIO(agent))
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        (self.root / "sha256sums.txt").write_text(f"{digest}  {archive.name}\n")

    def run_install(self, *args, ok=True):
        result = subprocess.run(["bash", str(self.script), "--mode", "node", "--version", "v-test", *args],
                                env=self.env, stdin=subprocess.DEVNULL, capture_output=True, text=True,
                                start_new_session=True, timeout=12)
        if ok:
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        else:
            self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        return result

    def credentials(self, old=True):
        path = self.root / "etc/ypanel/agent.json"
        if old:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text('{"coreUrl":"http://old.test","name":"node-old","token":"old-fixture-token"}')
            path.chmod(0o600)
        return path

    def actions(self):
        return (self.root / "systemctl.log").read_text()

    def test_install_without_pairing(self):
        result = self.run_install()
        self.assertIn("待配对", result.stdout)
        self.assertTrue((self.root / "opt/ypagent/ypagent").is_file())
        self.assertTrue((self.root / "usr/local/bin/ypagent").is_symlink())
        self.assertFalse(self.credentials(False).exists())
        self.assertFalse((self.root / "pair-count").exists())
        self.assertNotIn("restart", self.actions())
        unit = (self.root / "etc/systemd/system/ypagent.service").read_text()
        self.assertIn("ConditionPathExists=", unit)

    def test_reinstall_preserves_existing_pairing(self):
        path = self.credentials()
        before = path.read_bytes()
        self.run_install()
        self.assertEqual(path.read_bytes(), before)
        self.assertFalse((self.root / "pair-count").exists())
        self.assertIn("restart ypagent", self.actions())

    def test_existing_service_configuration_survives_reinstall(self):
        base = self.root / "etc/systemd/system/ypagent.service"
        base.write_text("[Service]\nExecStart=existing-base-command\n")
        dropin = self.root / "etc/systemd/system/ypagent.service.d/20-ypanel-pair.conf"
        dropin.parent.mkdir()
        dropin.write_text("[Service]\nExecStart=custom-existing-command\n")
        (self.root / "active").touch()
        self.run_install()
        self.assertIn("custom-existing-command", dropin.read_text())
        self.assertIn("existing-base-command", base.read_text())
        self.assertIn("restart ypagent", self.actions())

    def test_install_and_pair(self):
        self.env["YPANEL_AGENT_TOKEN"] = "fixture-stale-psk"
        self.run_install("--core", "http://core.test", "--code", "TESTCODE", "--node-name", "node-test")
        path = self.credentials(False)
        self.assertEqual(json.loads(path.read_text())["token"], "fixture-token")
        self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        self.assertEqual((self.root / "pair-count").read_text(), "pair\n")
        self.assertIn("restart ypagent", self.actions())
        self.assertEqual(list(path.parent.glob(".pair.*")), [])

    def test_pair_failure_does_not_retry_or_remove_credentials(self):
        path = self.credentials()
        before = path.read_bytes()
        self.env["TEST_PAIR_FAIL"] = "1"
        result = self.run_install("--core", "http://core.test", "--code", "TESTCODE", ok=False)
        self.assertIn("测试配对码已过期", result.stderr)
        self.assertEqual(path.read_bytes(), before)
        self.assertEqual((self.root / "pair-count").read_text(), "pair\n")
        self.assertNotIn("restart", self.actions())
        self.assertNotIn("stop", self.actions())

    def test_false_success_without_credentials_is_failure(self):
        path = self.credentials()
        before = path.read_bytes()
        self.env["TEST_AGENT_KIND"] = "false-success"
        self.run_install("--core", "http://core.test", "--code", "TESTCODE", ok=False)
        self.assertEqual(path.read_bytes(), before)
        self.assertNotIn("restart", self.actions())

    def test_legacy_without_pair_only(self):
        self.env["TEST_AGENT_KIND"] = "legacy"
        self.env["YPANEL_AGENT_TOKEN"] = "fixture-stale-psk"
        self.run_install("--core", "http://core.test", "--code", "TESTCODE")
        self.assertTrue(self.credentials(False).exists())
        self.assertEqual((self.root / "pair-count").read_text(), "pair\n")

    def test_legacy_failure_preserves_credentials_and_log(self):
        path = self.credentials()
        before = path.read_bytes()
        self.env.update(TEST_AGENT_KIND="legacy", TEST_PAIR_FAIL="1")
        self.run_install("--core", "http://core.test", "--code", "TESTCODE", ok=False)
        self.assertEqual(path.read_bytes(), before)
        self.assertIn("已过期", (self.root / "var/log/ypagent-pair.log").read_text())
        self.assertNotIn("restart", self.actions())

    def test_legacy_install_only_has_usable_instructions(self):
        self.env["TEST_AGENT_KIND"] = "legacy"
        result = self.run_install()
        self.assertIn("Ctrl+C", result.stdout)
        self.assertNotIn("-name node-1 -pair-only", result.stdout)

    def test_partial_pairing_parameters_fail_before_install(self):
        self.run_install("--core", "http://core.test", ok=False)
        self.assertFalse((self.root / "opt/ypagent/ypagent").exists())

    def test_service_failure_is_not_reported_as_success(self):
        self.credentials()
        self.env["TEST_START_FAIL"] = "1"
        result = self.run_install(ok=False)
        self.assertIn("重启失败", result.stderr)
        self.assertNotIn("节点 agent 安装完成", result.stdout)

    def test_partial_write_warning_is_failure(self):
        path = self.credentials()
        before = path.read_bytes()
        self.env["TEST_AGENT_KIND"] = "save-warning"
        self.run_install("--core", "http://core.test", "--code", "TESTCODE", ok=False)
        self.assertEqual(path.read_bytes(), before)
        self.assertNotIn("restart", self.actions())

    def test_uninstall_removes_owned_dropin_and_keeps_other_configuration(self):
        dropin = self.root / "etc/systemd/system/ypagent.service.d"
        dropin.mkdir()
        (dropin / "20-ypanel-pair.conf").write_text("owned")
        (dropin / "90-custom.conf").write_text("custom")
        self.run_install("--uninstall")
        self.assertFalse((dropin / "20-ypanel-pair.conf").exists())
        self.assertTrue((dropin / "90-custom.conf").exists())

    @unittest.skipUnless(os.environ.get("YPANEL_TEST_AGENT_BIN"), "set YPANEL_TEST_AGENT_BIN for binary integration")
    def test_real_agent_install_then_pair(self):
        self.package(Path(os.environ["YPANEL_TEST_AGENT_BIN"]).read_bytes())
        self.run_install()
        requests = []

        class Core(http.server.BaseHTTPRequestHandler):
            def do_POST(self):
                requests.append(json.loads(self.rfile.read(int(self.headers["Content-Length"]))))
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(b'{"code":0,"data":{"token":"integration-token","heartbeatInterval":30}}')

            def log_message(self, *_args):
                pass

        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Core)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            data = self.root / "etc/ypanel"
            result = subprocess.run([str(self.root / "usr/local/bin/ypagent"), "pair", "--core",
                                     f"http://127.0.0.1:{server.server_port}", "--code", "TESTCODE",
                                     "--name", "node-real", "--addr", "127.0.0.1:19527", "--data", str(data), "--no-start"],
                                    env=self.env, capture_output=True, text=True, timeout=5)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertEqual(json.loads(self.credentials(False).read_text())["name"], "node-real")
            self.assertEqual(requests[0]["addr"], "http://127.0.0.1:19527")
            self.assertNotIn("integration-token", result.stdout + result.stderr)
            info = subprocess.run([str(self.root / "usr/local/bin/ypagent"), "-data", str(data), "info"],
                                  env=self.env, capture_output=True, text=True, timeout=5)
            self.assertIn("node-real", info.stdout)

            # 原来的 flags / -pair-only 通道仍能配对，并且在保存后立即退出。
            binary = str(self.root / "usr/local/bin/ypagent")
            legacy_data = self.root / "legacy-data"
            flags = [binary, "-core", f"http://127.0.0.1:{server.server_port}", "-code", "TESTCODE",
                     "-name", "node-flags", "-addr", "127.0.0.1:19528", "-data", str(legacy_data), "-pair-only"]
            legacy = subprocess.run(flags, env=self.env, capture_output=True, text=True, timeout=5)
            self.assertEqual(legacy.returncode, 0, legacy.stdout + legacy.stderr)
            self.assertEqual(json.loads((legacy_data / "agent.json").read_text())["name"], "node-flags")

            # 落盘条件失败时不向 core 消费一次性配对码。
            blocked = self.root / "blocked-data"
            (blocked / "agent.json").mkdir(parents=True)
            flags[flags.index("-data") + 1] = str(blocked)
            failed = subprocess.run(flags, env=self.env, capture_output=True, text=True, timeout=5)
            self.assertNotEqual(failed.returncode, 0)
            self.assertEqual(len(requests), 2)
            self.assertIn("尚未发送配对请求", failed.stdout + failed.stderr)

            secrets = dict(self.env, YPANEL_PAIR_CODE="fixture-private-code", YPANEL_AGENT_TOKEN="fixture-private-psk")
            help_result = subprocess.run([binary, "-h"], env=secrets, capture_output=True, text=True, timeout=5)
            self.assertNotIn("fixture-private-code", help_result.stdout + help_result.stderr)
            self.assertNotIn("fixture-private-psk", help_result.stdout + help_result.stderr)
        finally:
            server.shutdown()
            server.server_close()
            thread.join()


if __name__ == "__main__":
    unittest.main()
