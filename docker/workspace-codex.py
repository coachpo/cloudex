#!/usr/bin/env python3
"""Launch Codex with this Workspace's gateway and a grant-specific home."""

import hashlib
from http.client import HTTPException
import json
import os
from pathlib import Path
import secrets
import shutil
import sys
import tempfile
import tomllib
from urllib.error import HTTPError
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener


CODEX = "/usr/local/libexec/cloudex-codex"
CREDENTIAL = Path("/run/cloudex/gateway.json")
CATALOG_LIMIT = 16 * 1024 * 1024
# Two 32 KiB files encoded as JSON, where an ASCII byte can take six bytes.
SETTINGS_LIMIT = 6 * 2 * 32 * 1024 + 1024

GATEWAY_ERRORS = {
    "instance_not_verified": "The Workspace container is waiting for gateway credential verification.",
    "reauth_required": "The bound authorization needs to be reauthorized.",
    "invalid_client": "The bound authorization's application registration was rejected. Reauthorize it in the Cloudex console.",
    "grant_disconnected": "The bound authorization was disconnected. Reauthorize it or bind another one in the Cloudex console.",
    "refresh_unavailable": "The bound authorization could not refresh its access token. Try again shortly.",
    "missing_inference_scope": "The bound authorization lacks plan inference permission.",
    "catalog_route_unverified": "The bound authorization's model catalog route is unverified.",
    "codex_route_unavailable": "The bound authorization's Codex route is unavailable.",
    "model_incompatible": "The model is incompatible with this authorization channel.",
    "no_compatible_models": "The bound authorization has no compatible models.",
}


class GatewayUnavailable(Exception):
    pass


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def load_credential():
    try:
        return json.loads(CREDENTIAL.read_text())
    except FileNotFoundError:
        raise GatewayUnavailable("This Workspace has no active Cloudex gateway credential. Check its authorization binding.")


def gateway_get(base, token, path, label, limit):
    request = Request(base + path, headers={"Authorization": "Bearer " + token})
    try:
        with build_opener(ProxyHandler({}), NoRedirect()).open(request, timeout=15) as response:
            body = response.read(limit + 1)
    except HTTPError as error:
        try:
            code = json.loads(error.read(4096))["error"]["code"]
        except (OSError, HTTPException, ValueError, KeyError, TypeError):
            code = None
        finally:
            error.close()
        if isinstance(code, str) and code in GATEWAY_ERRORS:
            raise GatewayUnavailable(GATEWAY_ERRORS[code])
        if error.code == 401 and code in (None, "invalid_gateway_credential"):
            raise GatewayUnavailable("The Workspace gateway credential is inactive. Check its authorization binding.")
        if error.code == 401:
            # The gateway passes on the provider's rejection of the bound authorization.
            raise GatewayUnavailable("The provider rejected the bound authorization. Try again, and reauthorize it in the Cloudex console if this continues.")
        raise GatewayUnavailable(f"The Cloudex {label} request failed (HTTP {error.code}).")
    except (OSError, HTTPException):
        raise GatewayUnavailable(f"Unable to reach the Cloudex {label}. Check gateway DNS and TLS.")
    if len(body) > limit:
        raise GatewayUnavailable(f"The Cloudex {label} is invalid.")
    return body


def load_catalog(base, token):
    catalog = gateway_get(base, token, "/models", "model catalog", CATALOG_LIMIT)
    try:
        models = json.loads(catalog)["models"]
        if not isinstance(models, list):
            raise ValueError()
        if not models:
            raise GatewayUnavailable("The bound authorization has no compatible models.")
        slugs = [model["slug"] for model in models]
        if any(not isinstance(slug, str) or not slug for slug in slugs):
            raise ValueError()
    except (ValueError, KeyError, TypeError):
        raise GatewayUnavailable("The Cloudex model catalog is invalid.")
    return catalog, slugs


def load_settings(base, token):
    body = gateway_get(base, token, "/codex-settings", "Codex startup settings", SETTINGS_LIMIT)
    try:
        settings = json.loads(body)
        config_toml, agents_md = settings["config_toml"], settings["agents_md"]
        if not isinstance(config_toml, str) or not isinstance(agents_md, str):
            raise ValueError()
        config = tomllib.loads(config_toml)
    except (ValueError, KeyError, TypeError):
        raise GatewayUnavailable("The Cloudex Codex startup settings are invalid.")
    return config_toml, agents_md, config


def atomic_write(target, data):
    with tempfile.NamedTemporaryFile(dir=target.parent, delete=False) as temporary:
        path = Path(temporary.name)
        try:
            temporary.write(data)
            temporary.flush()
            path.replace(target)
        finally:
            path.unlink(missing_ok=True)


def startup_snapshot(home, config_toml, agents_md):
    root = home / ".cloudex-startup"
    root.mkdir(parents=True, exist_ok=True)
    snapshot = Path(tempfile.mkdtemp(dir=root)).resolve()
    try:
        # Codex can reload these files after startup. Do not share a writable
        # settings directory between launches, even for the same grant.
        (snapshot / "config.toml").write_bytes(config_toml.encode())
        if agents_md:
            (snapshot / "AGENTS.md").write_bytes(agents_md.encode())
        return snapshot
    except OSError:
        shutil.rmtree(snapshot)
        raise


def configure(args):
    os.umask(0o077)
    root = Path.home().resolve() / ".codex" / "cloudex"
    try:
        credential = load_credential()
        base = credential["origin"].rstrip("/") + "/g/v1"
        token = credential["token"]
        catalog, slugs = load_catalog(base, token)
        namespace = f"{credential['grant_id']}-g{credential['grant_epoch']:d}"
        home = root / namespace
        config_toml, agents_md, config = load_settings(base, token)
        note = "Check the Workspace's Cloudex authorization binding."
    except GatewayUnavailable as error:
        if not args or args[0] != "app-server":
            raise
        # Desktop can initialize a protocol connection while the Workspace is
        # unbound. The custom provider requires a credential before any request.
        print(error, file=sys.stderr)
        base, token = "https://127.0.0.1:1/g/v1", None
        home = root / "unavailable"
        config_toml, agents_md, config = "", "", {}
        note = str(error)

    def quote(value):
        # JSON leaves DEL unescaped, but TOML requires an escape for it.
        return json.dumps(value, ensure_ascii=False).replace("\x7f", "\\u007f")

    provider = (
        '{name="Cloudex",'
        f'base_url={quote(base)},'
        'wire_api="responses",env_key="CLOUDEX_GATEWAY_TOKEN",'
        f'env_key_instructions={quote(note)},'
        'requires_openai_auth=false,supports_websockets=true,'
        'request_max_retries=0,stream_max_retries=0,'
        'env_http_headers={x-cloudex-run-id="CLOUDEX_GATEWAY_RUN_ID"}}'
    )
    policy = config.get("shell_environment_policy")
    policy = policy if isinstance(policy, dict) else {}
    if isinstance(policy.get("filters"), dict):
        # Codex replaces the filters table when an override selects legacy exclude.
        token_exclusion = 'shell_environment_policy.filters.CLOUDEX_GATEWAY_TOKEN="exclude"'
    else:
        exclude = policy.get("exclude")
        patterns = [pattern for pattern in exclude if isinstance(pattern, str)] if isinstance(exclude, list) else []
        exclusions = list(dict.fromkeys([*patterns, "CLOUDEX_GATEWAY_TOKEN"]))
        token_exclusion = "shell_environment_policy.exclude=" + quote(exclusions)
    overrides = [
        "-c", 'model_provider="cloudex"',
        "-c", 'cli_auth_credentials_store="file"',
        "-c", "model_providers.cloudex=" + provider,
        "-c", token_exclusion,
    ]
    env = os.environ.copy()
    for name in ("OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_SQLITE_HOME", "CLOUDEX_GATEWAY_TOKEN"):
        env.pop(name, None)
    env["CODEX_HOME"] = str(home)
    env["CLOUDEX_GATEWAY_RUN_ID"] = secrets.token_hex(16)
    snapshot = startup_snapshot(home, config_toml, agents_md)
    # Codex protects CODEX_* variables from overrides in CODEX_HOME/.env.
    env["CODEX_CLOUDEX_STARTUP_DIR"] = str(snapshot)
    try:
        if token is not None:
            path = home / ("models-" + hashlib.sha256(catalog).hexdigest() + ".json")
            atomic_write(path, catalog)
            preferred = config.get("model")
            model = preferred if preferred in slugs else slugs[0]
            overrides.extend(["-c", "model_catalog_json=" + quote(str(path)), "-c", "model=" + quote(model)])
            env["CLOUDEX_GATEWAY_TOKEN"] = token
        os.execve(CODEX, [CODEX, *overrides, *args], env)
    except OSError:
        shutil.rmtree(snapshot)
        raise


def main(args):
    if args in (["--version"], ["-V"], ["--help"], ["-h"]):
        os.execv(CODEX, [CODEX, *args])
    if args and args[0] in ("login", "logout"):
        raise GatewayUnavailable("Manage Codex authorization in the Cloudex console.")
    configure(args)


if __name__ == "__main__":
    try:
        main(sys.argv[1:])
    except GatewayUnavailable as error:
        print(error, file=sys.stderr)
        sys.exit(1)
    except (OSError, ValueError, KeyError, TypeError):
        print("Unable to prepare the Workspace Codex configuration.", file=sys.stderr)
        sys.exit(1)
