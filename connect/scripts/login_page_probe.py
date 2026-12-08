"""Checks how a login page (Authentik, Authelia) in front of a media server
treats a program, for docs/plans/login-connection-options.md.

    cd connect && uv run python scripts/login_page_probe.py https://music.example.com navidrome
    cd connect && uv run python scripts/login_page_probe.py https://jf.example.com jellyfin

Asks for the user name and the app password of the login page, not those of
the media server. Only reads, follows no redirects, and prints neither the
password nor any cookie's value, so its output can be passed on.

Inside the home network the address often leads past the login page. Then
--connect-to names the address the outside world reaches the server at, such
as one of Cloudflare's; certificate and host name stay those of the URL.

Wait a minute between two runs: Authentik remembers an app password that long
and signs in no new session meanwhile, so 5 and 6 would fail.
"""

import argparse
import getpass
import socket
import time
from urllib.parse import urlsplit

import httpx

_PATHS = {
    # No Subsonic login on purpose: "ok" without one means that Navidrome takes
    # the user name from the proxy.
    "navidrome": "/rest/ping.view?v=1.16.1&c=beacon-probe&f=json",
    "jellyfin": "/System/Info/Public",
}
_JELLYFIN_HEADER = {
    "Authorization": 'MediaBrowser Client="Beacon", Device="Probe", DeviceId="probe", Version="1"'
}
_TIMED_REQUESTS = 5


def _media_answer(response: httpx.Response) -> dict | None:
    """The media server's own answer, None if something else answered."""
    try:
        body = response.json()
    except ValueError:
        return None
    if not isinstance(body, dict):
        return None
    if isinstance(body.get("subsonic-response"), dict):
        return body["subsonic-response"]
    return body if "ServerName" in body and "Version" in body else None


def _describe(response: httpx.Response, host: str | None) -> str:
    if _media_answer(response) is not None:
        return f"media server answered (HTTP {response.status_code})"
    if response.is_redirect:
        target = urlsplit(response.headers.get("location", "")).hostname
        where = "the same host" if target in (None, host) else "another host"
        return f"redirected to {where} (HTTP {response.status_code})"
    kind = response.headers.get("content-type", "no content type").split(";")[0]
    return f"not the media server (HTTP {response.status_code}, {kind})"


def _names(client: httpx.Client) -> str:
    return ", ".join(sorted({cookie.name for cookie in client.cookies.jar})) or "none"


def _resolve_to(host: str | None, address: str) -> None:
    """Every connection to `host` goes to `address` from here on."""
    resolve = socket.getaddrinfo

    def resolve_here(name, *args, **kwargs):
        name_text = name.decode() if isinstance(name, bytes) else name
        return resolve(address if name_text == host else name, *args, **kwargs)

    socket.getaddrinfo = resolve_here


def probe(url: str, server: str, user: str, password: str) -> None:
    target = url.rstrip("/") + _PATHS[server]
    host = urlsplit(url).hostname
    access = httpx.BasicAuth(user, password)

    def ask(label: str, client: httpx.Client, **kwargs) -> httpx.Response:
        response = client.get(target, **kwargs)
        print(f"{label:<44} {_describe(response, host)}")
        return response

    def seconds(client: httpx.Client, **kwargs) -> float:
        started = time.monotonic()
        for _ in range(_TIMED_REQUESTS):
            client.get(target, **kwargs)
        return (time.monotonic() - started) / _TIMED_REQUESTS

    with httpx.Client(timeout=20) as client:
        # One client from here to the end, keeping its cookies as a browser
        # does. Traefik passes the cookie of a refusal on but by default not
        # that of a successful check, and Authentik signs in the session the
        # first one belongs to.
        if _media_answer(ask("1. without access", client)) is not None:
            print("\nThis path is not behind the login page, so the rest would prove nothing.")
            return
        print(f"   cookies: {_names(client)}")

        with httpx.Client(timeout=20) as other:
            ask("2. wrong app password", other, auth=httpx.BasicAuth(user, "wrong-on-purpose"))
        if server == "jellyfin":
            with httpx.Client(timeout=20) as other:
                ask("3. only Jellyfin's own header", other, headers=_JELLYFIN_HEADER)

        answer = _media_answer(ask("4. app password", client, auth=access))
        print(f"   cookies: {_names(client)}")
        if answer is None:
            print("\nThe app password does not get through.")
            return
        if server == "navidrome":
            trusts = answer.get("status") == "ok"
            print(f"   Navidrome takes the user from the proxy: {'YES' if trusts else 'no'}")

        by_cookie = _media_answer(ask("5. only the cookie", client)) is not None
        if server == "jellyfin":
            ask("6. the cookie and Jellyfin's own header", client, headers=_JELLYFIN_HEADER)
        if by_cookie:
            print(f"   per request with the cookie: {seconds(client) * 1000:.0f} ms")
        client.cookies.clear()
        print(f"   per request with the password: {seconds(client, auth=access) * 1000:.0f} ms")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("url", help="the address behind the login page")
    parser.add_argument("server", choices=sorted(_PATHS))
    parser.add_argument("--connect-to", metavar="IP", help="connect there instead")
    args = parser.parse_args()
    if urlsplit(args.url).scheme != "https":
        parser.error("the address has to be https://, the app password is sent to it")
    if args.connect_to:
        _resolve_to(urlsplit(args.url).hostname, args.connect_to)
    user = input("User name at the login page: ").strip()
    password = getpass.getpass("App password: ")
    try:
        probe(args.url, args.server, user, password)
    except httpx.HTTPError as e:
        print(f"Request failed: {type(e).__name__}: {e}")


if __name__ == "__main__":
    main()
