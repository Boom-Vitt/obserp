import ipaddress
import json
import socket
from http.client import HTTPException
from urllib.error import HTTPError, URLError
from urllib.parse import urlsplit, urlunsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener


class InferenceError(Exception):
    def __init__(self, kind, status=None):
        self.kind = kind
        self.status = status
        super().__init__(kind)


def completion_url(base_url):
    try:
        parts = urlsplit(base_url)
        host = parts.hostname
        port = parts.port
    except (ValueError, TypeError):
        raise ValueError("invalid base URL") from None
    try:
        local = host == "localhost" or ipaddress.ip_address(host).is_loopback
    except ValueError:
        local = False
    if (not local or parts.scheme not in ("http", "https") or parts.username is not None
            or parts.password is not None or parts.query or parts.fragment
            or parts.path.rstrip("/") not in ("", "/v1")):
        raise ValueError("base URL must be a loopback HTTP URL with an optional /v1 path")
    if port is not None and not 1 <= port <= 65535:
        raise ValueError("invalid base URL port")
    # Resolve localhost to a literal so a changed hosts file cannot route the request remotely.
    netloc = "127.0.0.1" if host == "localhost" else parts.netloc
    if host == "localhost" and port is not None:
        netloc += ":" + str(port)
    return urlunsplit((parts.scheme, netloc, "/v1/chat/completions", "", ""))


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Client:
    def __init__(self, base_url, timeout=60):
        self.url = completion_url(base_url)
        self.timeout = timeout
        self.opener = build_opener(ProxyHandler({}), NoRedirect())

    def complete(self, payload):
        request = Request(self.url, data=json.dumps(payload, ensure_ascii=False, allow_nan=False).encode(),
                          headers={"Content-Type": "application/json"}, method="POST")
        try:
            with self.opener.open(request, timeout=self.timeout) as response:
                raw = response.read(16 * 1024 * 1024 + 1)
                if len(raw) > 16 * 1024 * 1024:
                    raise InferenceError("response_too_large")
                declared = response.headers.get("Content-Length")
                if declared is not None and (not declared.isdecimal() or int(declared) != len(raw)):
                    raise InferenceError("connection_error")
                def invalid_constant(_):
                    raise ValueError("nonfinite JSON")
                result = json.loads(raw, parse_constant=invalid_constant)
                json.dumps(result, allow_nan=False)
        except HTTPError as error:
            error.close()
            raise InferenceError("http_error", error.code) from None
        except (socket.timeout, TimeoutError):
            raise InferenceError("timeout") from None
        except URLError as error:
            raise InferenceError("timeout" if isinstance(error.reason, socket.timeout) else "connection_error") from None
        except (ValueError, UnicodeDecodeError, RecursionError):
            raise InferenceError("invalid_json") from None
        except (OSError, HTTPException):
            raise InferenceError("connection_error") from None
        if not isinstance(result, dict) or "error" in result:
            raise InferenceError("runtime_error")
        choices = result.get("choices")
        if (not isinstance(choices, list) or not choices or not isinstance(choices[0], dict)
                or not isinstance(choices[0].get("message"), dict)):
            raise InferenceError("invalid_response")
        message = choices[0]["message"]
        if not isinstance(message.get("content"), (str, type(None))) or not (
                isinstance(message.get("content"), str) or isinstance(message.get("tool_calls"), list)):
            raise InferenceError("invalid_response")
        return result
