from contextlib import closing
import http.client
import json
from pathlib import Path
import socket
import ssl
from urllib.parse import urlsplit


def probe(credential):
    origin = urlsplit(credential["origin"])
    connect = {"https": http.client.HTTPSConnection, "http": http.client.HTTPConnection}.get(origin.scheme)
    if connect is None:
        return 10
    try:
        # Preserve IPv6 brackets so http.client can distinguish the address from the port.
        with closing(connect(origin.netloc, timeout=4)) as connection:
            connection.request("GET", "/g/v1/codex-settings", headers={
                "Authorization": "Bearer " + credential["token"],
            })
            response = connection.getresponse()
            if response.status in (401, 403):
                return 14  # Authentication
            if 300 <= response.status < 400 or response.status in (404, 405):
                return 13  # Route
            if response.status != 200:
                return 16  # Gateway response
            if response.headers.get_content_type() != "application/json":
                return 13
            # Two 32 KiB startup files, with at most six JSON bytes per source byte.
            limit = 6 * 2 * 32 * 1024 + 1024
            data = response.read(limit + 1)
            settings = json.loads(data) if len(data) <= limit else None
            if not isinstance(settings, dict) or not all(
                isinstance(settings.get(key), str) for key in ("config_toml", "agents_md")
            ):
                return 13
            return 0
    except socket.gaierror:
        return 11  # DNS
    except ssl.SSLError:
        return 12  # TLS
    except (OSError, http.client.HTTPException):
        return 15  # Connection
    except ValueError:
        return 13


if __name__ == "__main__":
    try:
        installed = json.loads(Path("/run/cloudex/gateway.json").read_bytes())
    except (OSError, ValueError):
        raise SystemExit(10)
    raise SystemExit(probe(installed))
