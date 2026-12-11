from concurrent.futures import ThreadPoolExecutor
from contextlib import redirect_stderr
from http.client import HTTPResponse
import importlib.util
import io
import json
from pathlib import Path
from tempfile import TemporaryDirectory
from threading import Event, local
import tomllib
import unittest
from unittest.mock import Mock, patch
from urllib.error import HTTPError


spec = importlib.util.spec_from_file_location("workspace_codex", Path(__file__).with_name("workspace-codex.py"))
workspace_codex = importlib.util.module_from_spec(spec)
spec.loader.exec_module(workspace_codex)

CREDENTIAL = {"origin": "https://gateway.example.test", "token": "fixture", "grant_id": "grant", "grant_epoch": 1}
CATALOG = b'{"models":[{"slug":"first-model"},{"slug":"preferred-model"}]}'


def interrupted_response(status):
    socket = Mock()
    socket.makefile.return_value = io.BytesIO(
        b"HTTP/1.1 " + status + b"\r\nTransfer-Encoding: chunked\r\n\r\n10\r\n{}"
    )
    response = HTTPResponse(socket)
    response.begin()
    return response


class CatalogConnectionTest(unittest.TestCase):
    def test_app_server_starts_without_a_credential_after_catalog_read_fails(self):
        stderr = io.StringIO()
        with (
            TemporaryDirectory() as directory,
            patch.object(Path, "home", return_value=Path(directory)),
            patch.object(workspace_codex, "os") as launch,
            patch.object(workspace_codex, "load_credential", return_value=CREDENTIAL),
            patch.object(workspace_codex, "build_opener") as build_opener,
            redirect_stderr(stderr),
        ):
            launch.environ = {}
            build_opener.return_value.open.return_value = interrupted_response(b"200 OK")

            workspace_codex.main(["app-server"])

            launch.execve.assert_called_once()
            _, args, env = launch.execve.call_args.args
            self.assertEqual(args[-1], "app-server")
            overrides = tomllib.loads("\n".join(args[2:-1:2]))
            self.assertEqual(overrides["model_provider"], "cloudex")
            self.assertEqual(overrides["shell_environment_policy"]["exclude"], ["CLOUDEX_GATEWAY_TOKEN"])
            provider = overrides["model_providers"]["cloudex"]
            self.assertEqual(provider["base_url"], "https://127.0.0.1:1/g/v1")
            self.assertIn("Unable to reach the Cloudex model catalog", provider["env_key_instructions"])
            self.assertNotIn("CLOUDEX_GATEWAY_TOKEN", env)
            self.assertEqual(Path(env["CODEX_HOME"]).name, "unavailable")
            snapshot = Path(env["CODEX_CLOUDEX_STARTUP_DIR"])
            self.assertEqual(snapshot.parent, Path(env["CODEX_HOME"]) / ".cloudex-startup")
            self.assertEqual((snapshot / "config.toml").read_bytes(), b"")
            self.assertIn("Unable to reach the Cloudex model catalog", stderr.getvalue())
            build_opener.return_value.open.assert_called_once()

    def test_incomplete_error_body_preserves_http_status(self):
        response = interrupted_response(b"503 Service Unavailable")
        error = HTTPError("https://gateway.example.test/g/v1/models", 503, response.reason, response.headers, response)
        with patch.object(workspace_codex, "build_opener") as build_opener:
            build_opener.return_value.open.side_effect = error

            with self.assertRaisesRegex(workspace_codex.GatewayUnavailable, "HTTP 503"):
                workspace_codex.load_catalog("https://gateway.example.test/g/v1", "fixture")


    def test_rejections_name_the_failing_part(self):
        cases = (
            (401, b'{"error":{"code":"invalid_gateway_credential"}}', "gateway credential is inactive"),
            (401, b"not json", "gateway credential is inactive"),
            (401, b'{"error":{"code":"invalid_client"}}', "application registration was rejected"),
            (401, b'{"error":{"code":"grant_disconnected"}}', "was disconnected"),
            (401, b'{"error":{"code":"authorization_rejected"}}', "provider rejected the bound authorization"),
            (401, b'{"error":{"code":"token_expired"}}', "provider rejected the bound authorization"),
            (503, b'{"error":{"code":"refresh_unavailable"}}', "could not refresh its access token"),
        )
        for status, body, message in cases:
            with self.subTest(status=status, body=body):
                error = HTTPError("https://gateway.example.test/g/v1/models", status, "fixture", {}, io.BytesIO(body))
                with patch.object(workspace_codex, "build_opener") as build_opener:
                    build_opener.return_value.open.side_effect = error
                    with self.assertRaisesRegex(workspace_codex.GatewayUnavailable, message):
                        workspace_codex.load_catalog("https://gateway.example.test/g/v1", "fixture")


class StartupSettingsTest(unittest.TestCase):
    def setUp(self):
        directory = Path(self.enterContext(TemporaryDirectory())).resolve()
        self.home = directory / ".codex" / "cloudex" / "grant-g1"
        self.enterContext(patch.object(Path, "home", return_value=directory))
        self.launch = self.enterContext(patch.object(workspace_codex, "os"))
        self.launch.environ = {
            "CLOUDEX_GATEWAY_TOKEN": "stale",
            "OPENAI_API_KEY": "synthetic",
            "CODEX_API_KEY": "synthetic",
            "CODEX_SQLITE_HOME": "/fixture",
            "CODEX_CLOUDEX_STARTUP_DIR": "/old-snapshot",
        }
        self.load_credential = self.enterContext(patch.object(workspace_codex, "load_credential", return_value=CREDENTIAL))
        self.build_opener = self.enterContext(patch.object(workspace_codex, "build_opener"))
        self.open = self.build_opener.return_value.open

    def start(self, config_toml, agents_md):
        settings = json.dumps({"config_toml": config_toml, "agents_md": agents_md}).encode()
        self.open.side_effect = [io.BytesIO(CATALOG), io.BytesIO(settings)]
        workspace_codex.main(["exec", "fixture"])
        _, args, env = self.launch.execve.call_args.args
        self.assertEqual(args[-2:], ["exec", "fixture"])
        return tomllib.loads("\n".join(args[2:-2:2])), env

    def test_applies_raw_files_and_overrides_with_preferred_model(self):
        config = (
            '# 配置 🚀\r\nmodel = "preferred-model"\r\nmodel_context_window = 50000\r\n\r\n'
            '[mcp_servers.fixture]\r\ncommand = "fixture-mcp"\r\n'
            '[shell_environment_policy]\r\ninherit = "core"\r\n'
            'exclude = ["SECRET_*", "CLOUDEX_GATEWAY_TOKEN", "SECRET_*", "🐚"]\r\n'
        )
        instructions = "# 工作说明\r\nFixture instructions.\r\n"
        overrides, env = self.start(config, instructions)

        self.assertEqual(Path(env["CODEX_HOME"]), self.home)
        snapshot = Path(env["CODEX_CLOUDEX_STARTUP_DIR"])
        self.assertEqual(snapshot.parent, self.home / ".cloudex-startup")
        self.assertEqual((snapshot / "config.toml").read_bytes(), config.encode())
        self.assertEqual((snapshot / "AGENTS.md").read_bytes(), instructions.encode())
        catalog = Path(overrides.pop("model_catalog_json"))
        self.assertEqual(catalog.parent, self.home)
        self.assertEqual(catalog.read_bytes(), CATALOG)
        self.assertEqual(overrides, {
            "model_provider": "cloudex",
            "cli_auth_credentials_store": "file",
            "model_providers": {"cloudex": {
                "name": "Cloudex",
                "base_url": CREDENTIAL["origin"] + "/g/v1",
                "wire_api": "responses",
                "env_key": "CLOUDEX_GATEWAY_TOKEN",
                "env_key_instructions": "Check the Workspace's Cloudex authorization binding.",
                "requires_openai_auth": False,
                "supports_websockets": True,
                "request_max_retries": 0,
                "stream_max_retries": 0,
                "env_http_headers": {"x-cloudex-run-id": "CLOUDEX_GATEWAY_RUN_ID"},
            }},
            "shell_environment_policy": {"exclude": ["SECRET_*", "CLOUDEX_GATEWAY_TOKEN", "🐚"]},
            "model": "preferred-model",
        })
        self.assertEqual(env["CLOUDEX_GATEWAY_TOKEN"], CREDENTIAL["token"])
        self.assertRegex(env["CLOUDEX_GATEWAY_RUN_ID"], r"^[0-9a-f]{32}$")
        for name in ("OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_SQLITE_HOME"):
            self.assertNotIn(name, env)
        requests = self.open.call_args_list
        self.assertEqual([call.args[0].full_url for call in requests], [
            CREDENTIAL["origin"] + "/g/v1/models",
            CREDENTIAL["origin"] + "/g/v1/codex-settings",
        ])
        for call in requests:
            request = call.args[0]
            self.assertEqual(request.get_method(), "GET")
            self.assertEqual(request.get_header("Authorization"), "Bearer fixture")
            self.assertEqual(call.kwargs["timeout"], 15)
        for call in self.build_opener.call_args_list:
            proxy, redirect = call.args
            self.assertEqual(proxy.proxies, {})
            self.assertIsInstance(redirect, workspace_codex.NoRedirect)

    def test_new_launch_observes_cleared_settings_without_changing_previous_snapshot(self):
        _, env = self.start('model = "preferred-model"', "# Previous instructions\n")
        previous = Path(env["CODEX_CLOUDEX_STARTUP_DIR"])

        overrides, env = self.start('model = "unavailable-model"\n', "")
        current = Path(env["CODEX_CLOUDEX_STARTUP_DIR"])
        self.assertEqual(overrides["model"], "first-model")
        self.assertEqual(overrides["shell_environment_policy"]["exclude"], ["CLOUDEX_GATEWAY_TOKEN"])
        self.assertEqual((current / "config.toml").read_bytes(), b'model = "unavailable-model"\n')
        self.assertFalse((current / "AGENTS.md").exists())
        self.assertEqual((previous / "config.toml").read_bytes(), b'model = "preferred-model"')
        self.assertEqual((previous / "AGENTS.md").read_bytes(), b"# Previous instructions\n")

        overrides, env = self.start("", "")
        self.assertEqual(overrides["model"], "first-model")
        self.assertEqual((Path(env["CODEX_CLOUDEX_STARTUP_DIR"]) / "config.toml").read_bytes(), b"")

    def test_concurrent_launches_read_their_own_snapshot_and_keep_the_same_history_home(self):
        self.launch.environ.pop("CODEX_CLOUDEX_STARTUP_DIR")
        first_ready = Event()
        second_started = Event()
        launch = local()
        first = ('model = "first-model"\n', "# First revision\n")
        second = ('model = "preferred-model"\n', "# Second revision\n")
        self.home.mkdir(parents=True)
        history = self.home / "history.jsonl"
        history.write_bytes(b"fixture history")

        def settings(*_):
            config, agents = launch.files
            return config, agents, tomllib.loads(config)

        def execve(_binary, args, env):
            if launch.files == first:
                first_ready.set()
                self.assertTrue(second_started.wait(5), "second launch did not reach exec")
            home = Path(env["CODEX_HOME"])
            snapshot = Path(env.get("CODEX_CLOUDEX_STARTUP_DIR", home))
            overrides = tomllib.loads("\n".join(args[2:-2:2]))
            launch.observed = (
                overrides["model"], (snapshot / "config.toml").read_text(),
                (snapshot / "AGENTS.md").read_text(), home, snapshot,
            )
            if launch.files == second:
                second_started.set()

        def start(files):
            launch.files = files
            workspace_codex.main(["exec", "fixture"])
            return launch.observed

        with (
            patch.object(workspace_codex, "load_catalog", return_value=(CATALOG, ["first-model", "preferred-model"])),
            patch.object(workspace_codex, "load_settings", side_effect=settings),
            ThreadPoolExecutor(max_workers=2) as workers,
        ):
            self.launch.execve.side_effect = execve
            initial = workers.submit(start, first)
            self.assertTrue(first_ready.wait(5), "first launch did not reach exec")
            latest = workers.submit(start, second).result(5)
            original = initial.result(5)

        self.assertEqual(original[:4], ("first-model", *first, self.home))
        self.assertEqual(latest[:4], ("preferred-model", *second, self.home))
        self.assertNotEqual(original[4], latest[4])
        self.assertEqual(history.read_bytes(), b"fixture history")

    def test_keyed_shell_filters_keep_the_keyed_representation(self):
        config = '[shell_environment_policy.filters]\n"SECRET_*" = "exclude"\n"PATH" = "include"\n'
        overrides, env = self.start(config, "")

        self.assertEqual((Path(env["CODEX_CLOUDEX_STARTUP_DIR"]) / "config.toml").read_bytes(), config.encode())
        self.assertEqual(overrides["shell_environment_policy"], {
            "filters": {"CLOUDEX_GATEWAY_TOKEN": "exclude"},
        })

    def test_settings_request_failure_reports_stage_and_http_status(self):
        url = CREDENTIAL["origin"] + "/g/v1/codex-settings"
        error = HTTPError(url, 503, "Service Unavailable", {}, io.BytesIO(b"{}"))
        self.open.side_effect = [io.BytesIO(CATALOG), error]
        with self.assertRaisesRegex(workspace_codex.GatewayUnavailable, r"Codex startup settings request failed \(HTTP 503\)"):
            workspace_codex.main(["exec", "fixture"])
        self.launch.execve.assert_not_called()

    def test_unbound_app_server_skips_gateway_requests_and_clears_settings(self):
        self.load_credential.side_effect = workspace_codex.GatewayUnavailable("No active credential.")
        unavailable = self.home.with_name("unavailable")
        unavailable.mkdir(parents=True)
        (unavailable / "AGENTS.md").write_text("Old instructions")
        (unavailable / "config.toml").write_text('model = "old-model"')
        with redirect_stderr(io.StringIO()):
            workspace_codex.main(["app-server"])

        self.open.assert_not_called()
        _, args, env = self.launch.execve.call_args.args
        self.assertEqual(args[-1], "app-server")
        overrides = tomllib.loads("\n".join(args[2:-1:2]))
        self.assertEqual(overrides["model_provider"], "cloudex")
        self.assertEqual(overrides["cli_auth_credentials_store"], "file")
        self.assertNotIn("model_catalog_json", overrides)
        self.assertNotIn("model", overrides)
        self.assertNotIn("CLOUDEX_GATEWAY_TOKEN", env)
        self.assertEqual(Path(env["CODEX_HOME"]), unavailable)
        snapshot = Path(env["CODEX_CLOUDEX_STARTUP_DIR"])
        self.assertEqual(snapshot.parent, unavailable / ".cloudex-startup")
        self.assertEqual((snapshot / "config.toml").read_bytes(), b"")
        self.assertFalse((snapshot / "AGENTS.md").exists())
