"""Tests for a client certificate entered on the login page: reading what was
chosen there (core/client_cert.py) and showing it to a real server that asks
for one, through the gate (core/media_gate.py)."""

import base64
import datetime
import http.server
import os
import ssl
import tempfile
import threading

import httpx
import pytest
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.hazmat.primitives.serialization import pkcs12
from cryptography.x509.oid import NameOID

from core import accounts, client_cert, login_access, media_gate, media_login
from media.login_errors import LoginFailed, classify_login_error

PEM = serialization.Encoding.PEM
PKCS8 = serialization.PrivateFormat.PKCS8


def _certificate(name, issuer=None, issuer_key=None, days=1, ca=False):
    key = ec.generate_private_key(ec.SECP256R1())
    subject = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, name)])
    now = datetime.datetime.now(datetime.UTC)
    builder = (
        x509.CertificateBuilder()
        .subject_name(subject)
        .issuer_name(issuer.subject if issuer else subject)
        .public_key(key.public_key())
        .serial_number(x509.random_serial_number())
        .not_valid_before(now - datetime.timedelta(days=3))
        .not_valid_after(now + datetime.timedelta(days=days))
        .add_extension(x509.BasicConstraints(ca=ca, path_length=None), critical=True)
        .add_extension(x509.SubjectAlternativeName([x509.DNSName("localhost")]), False)
        .add_extension(x509.SubjectKeyIdentifier.from_public_key(key.public_key()), False)
        .add_extension(
            x509.AuthorityKeyIdentifier.from_issuer_public_key((issuer_key or key).public_key()),
            critical=False,
        )
    )
    if ca:
        usage = dict.fromkeys(
            (
                "digital_signature",
                "content_commitment",
                "key_encipherment",
                "data_encipherment",
                "key_agreement",
                "encipher_only",
                "decipher_only",
            ),
            False,
        )
        builder = builder.add_extension(
            x509.KeyUsage(key_cert_sign=True, crl_sign=True, **usage), critical=True
        )
    return builder.sign(issuer_key or key, hashes.SHA256()), key


CA, CA_KEY = _certificate("ca", ca=True)
MINE, MY_KEY = _certificate("alice", CA, CA_KEY)
STRANGER, STRANGERS_KEY = _certificate("stranger")


def _cert_pem(*certs) -> bytes:
    return b"".join(c.public_bytes(PEM) for c in certs)


def _key_pem(key, password=None) -> bytes:
    encryption = (
        serialization.BestAvailableEncryption(password)
        if password
        else serialization.NoEncryption()
    )
    return key.private_bytes(PEM, PKCS8, encryption)


def _p12(cert, key, password=b"pw") -> bytes:
    encryption = (
        serialization.BestAvailableEncryption(password)
        if password
        else serialization.NoEncryption()
    )
    return pkcs12.serialize_key_and_certificates(b"me", key, cert, [CA], encryption)


def _upload(*files: bytes, password="") -> dict:
    return {"files": [base64.b64encode(f).decode() for f in files], "password": password}


# ── reading what was chosen ──────────────────────────────────────────────────


@pytest.mark.parametrize(
    "upload",
    [
        _upload(_p12(MINE, MY_KEY), password="pw"),
        _upload(_p12(MINE, MY_KEY, None)),
        _upload(_cert_pem(MINE), _key_pem(MY_KEY)),
        _upload(_key_pem(MY_KEY), _cert_pem(MINE)),
        _upload(_key_pem(MY_KEY) + _cert_pem(CA, MINE)),
        _upload(_cert_pem(MINE), _key_pem(MY_KEY, b"pw"), password="pw"),
        _upload(_cert_pem(MINE), _key_pem(MY_KEY), password="not needed"),
        _upload(MINE.public_bytes(serialization.Encoding.DER), _key_pem(MY_KEY)),
    ],
)
def test_the_usual_files_are_understood(upload):
    pem = client_cert.from_upload(upload).encode()
    assert x509.load_pem_x509_certificates(pem)[0] == MINE
    assert b"-----BEGIN PRIVATE KEY-----" in pem


@pytest.mark.parametrize(
    ("upload", "reason"),
    [
        (_upload(_p12(MINE, MY_KEY), password="wrong"), "certificate_password"),
        (_upload(_p12(MINE, MY_KEY)), "certificate_password"),
        (_upload(_cert_pem(MINE), _key_pem(MY_KEY, b"pw")), "certificate_password"),
        (_upload(_cert_pem(MINE), _key_pem(MY_KEY, b"pw"), password="x"), "certificate_password"),
        (_upload(_cert_pem(MINE)), "certificate_invalid"),
        (_upload(_key_pem(MY_KEY)), "certificate_invalid"),
        (_upload(_cert_pem(MINE), _key_pem(STRANGERS_KEY)), "certificate_invalid"),
        (_upload(b"holiday.jpg"), "certificate_invalid"),
        (
            _upload(b"-----BEGIN CERTIFICATE-----\nno\n-----END CERTIFICATE-----"),
            "certificate_invalid",
        ),
        (_upload(), "certificate_invalid"),
        ({"files": ["%%%"]}, "certificate_invalid"),
        ({"files": "abc"}, "certificate_invalid"),
        (None, "certificate_invalid"),
    ],
)
def test_anything_else_is_refused_with_the_reason(upload, reason):
    with pytest.raises(LoginFailed) as failed:
        media_gate.checked_access({"kind": "certificate", "certificate": upload})
    assert failed.value.reason == reason


def test_an_expired_one_is_named():
    expired, key = _certificate("old", CA, CA_KEY, days=-1)
    with pytest.raises(LoginFailed) as failed:
        client_cert.from_upload(_upload(_cert_pem(expired), _key_pem(key)))
    assert failed.value.reason == "certificate_expired"


def test_the_key_is_never_on_disk_in_the_clear(monkeypatch, tmp_path):
    pem = client_cert.from_upload(_upload(_cert_pem(MINE), _key_pem(MY_KEY)))
    monkeypatch.setattr(tempfile, "tempdir", str(tmp_path))
    seen = []
    load = ssl.SSLContext.load_cert_chain

    def spy(self, path, *args, **kwargs):
        with open(path, "rb") as f:
            seen.append(f.read())
        return load(self, path, *args, **kwargs)

    monkeypatch.setattr(ssl.SSLContext, "load_cert_chain", spy)
    client_cert.own_ssl_context(pem)
    assert b"ENCRYPTED PRIVATE KEY" in seen[0]
    assert b"BEGIN PRIVATE KEY" not in seen[0]
    assert os.listdir(tmp_path) == []


# ── a server that asks for one ───────────────────────────────────────────────


class _Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.server.seen.append(self.connection.getpeercert())
        body = b'{"subsonic-response": {"status": "ok"}}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


class _Server(http.server.ThreadingHTTPServer):
    def handle_error(self, request, client_address):
        pass


@pytest.fixture(params=[ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3])
def server(request, tmp_path, monkeypatch):
    cert, key = _certificate("localhost", CA, CA_KEY)
    (tmp_path / "server.pem").write_bytes(_cert_pem(cert) + _key_pem(key))
    (tmp_path / "ca.pem").write_bytes(_cert_pem(CA))
    monkeypatch.setenv("SSL_CERT_FILE", str(tmp_path / "ca.pem"))
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.minimum_version = ctx.maximum_version = request.param
    ctx.load_cert_chain(tmp_path / "server.pem")
    ctx.load_verify_locations(tmp_path / "ca.pem")
    ctx.verify_mode = ssl.CERT_REQUIRED
    http_server = _Server(("127.0.0.1", 0), _Handler)
    http_server.seen = []
    http_server.socket = ctx.wrap_socket(
        http_server.socket, server_side=True, do_handshake_on_connect=False
    )
    http_server.url = f"https://localhost:{http_server.server_address[1]}"
    threading.Thread(target=http_server.serve_forever, daemon=True).start()
    yield http_server
    http_server.shutdown()
    http_server.server_close()


def _access(cert, key, **login):
    upload = _upload(_cert_pem(cert), _key_pem(key))
    return media_gate.checked_access({"kind": "certificate", **login, "certificate": upload})


async def _ask(url, access):
    gate = media_gate.Gate(media_gate.origin_of(url), access)
    try:
        response = await gate.request("GET", "/rest/ping.view", [])
        await response.aread()
        return response.status_code
    finally:
        await gate.aclose()


async def test_the_server_is_shown_the_certificate(server):
    assert await _ask(server.url, _access(MINE, MY_KEY)) == 200
    assert (("commonName", "alice"),) in server.seen[0]["subject"]


async def test_it_goes_along_with_a_login_page_too(server):
    login = {"kind": "headers", "headers": {"x-token": "1"}}
    assert await _ask(server.url, _access(MINE, MY_KEY, **login)) == 200


# Several times: whether the request is still written before the server hangs
# up is a race, and each outcome is a different error.
_OFTEN = 25


async def test_one_the_server_does_not_know_is_refused_as_that(server):
    for _ in range(_OFTEN):
        with pytest.raises(LoginFailed) as failed:
            await _ask(server.url, _access(STRANGER, STRANGERS_KEY))
        assert failed.value.reason == "certificate_rejected"


async def test_an_access_alone_says_that_the_certificate_is_missing(server, monkeypatch):
    trusting = ssl.create_default_context(cafile=os.environ["SSL_CERT_FILE"])
    monkeypatch.setattr(client_cert, "ssl_context", lambda: trusting)
    access = {"kind": "headers", "headers": {"x-token": "1"}}
    for _ in range(_OFTEN):
        with pytest.raises(LoginFailed) as failed:
            await _ask(server.url, access)
        assert failed.value.reason == "certificate_required"


async def test_a_lost_connection_is_not_blamed_on_the_certificate(server, monkeypatch):
    def lost(request):
        raise httpx.ReadError("", request=request)

    monkeypatch.setattr(media_gate, "_VERDICT_SECONDS", 0.3)
    access = _access(MINE, MY_KEY)
    gate = media_gate.gate_for(server.url, access)
    gate._ssl = client_cert.own_ssl_context(access["certificate"])
    gate._client = httpx.AsyncClient(transport=httpx.MockTransport(lost))
    with pytest.raises(httpx.ReadError):
        await gate.request("GET", "/rest/ping.view", [])


def test_without_one_the_login_says_what_is_missing(server):
    with pytest.raises(httpx.TransportError) as failed:
        httpx.get(server.url, verify=ssl.create_default_context(cafile=os.environ["SSL_CERT_FILE"]))
    assert classify_login_error(failed.value) == "certificate_required"


async def test_the_operators_certificate_comes_first(server, monkeypatch, tmp_path):
    other, key = _certificate("operator", CA, CA_KEY)
    (tmp_path / "operator.pem").write_bytes(_cert_pem(other) + _key_pem(key))
    monkeypatch.setattr(client_cert, "CERT_FILE", str(tmp_path / "operator.pem"))
    assert await _ask(server.url, _access(MINE, MY_KEY)) == 200
    assert (("commonName", "operator"),) in server.seen[0]["subject"]


# ── nginx, which says it in a page ───────────────────────────────────────────


def _nginx(request):
    page = "<html><title>400 No required SSL certificate was sent</title></html>"
    return httpx.Response(400, html=page, request=request)


def test_nginxs_page_is_understood():
    response = _nginx(httpx.Request("GET", "https://music.example"))
    with pytest.raises(httpx.HTTPStatusError) as failed:
        response.raise_for_status()
    assert classify_login_error(failed.value) == "certificate_required"


async def test_nginxs_page_despite_a_certificate_is_a_refusal():
    access = _access(MINE, MY_KEY)
    gate = media_gate.gate_for("https://music.example", access)
    gate._client = httpx.AsyncClient(transport=httpx.MockTransport(_nginx))
    with pytest.raises(LoginFailed) as failed:
        await gate.request("GET", "/rest/ping.view", [])
    assert failed.value.reason == "certificate_rejected"


async def test_a_login_page_behind_the_certificate_is_named():
    def page(request):
        return httpx.Response(302, headers={"location": "https://auth.example"})

    gate = media_gate.gate_for("https://music.example", _access(MINE, MY_KEY))
    gate._client = httpx.AsyncClient(transport=httpx.MockTransport(page))
    with pytest.raises(LoginFailed) as failed:
        await gate.request("GET", "/rest/ping.view", [])
    assert failed.value.reason == "login_page"


# ── keeping it ───────────────────────────────────────────────────────────────


def test_it_is_kept_sealed_like_any_access():
    access = _access(MINE, MY_KEY)
    key = login_access.store("subsonic", "https://music.example", "alice", "secret", access)
    with open(accounts.secrets("subsonic", "https://music.example", "alice").path) as f:
        assert "PRIVATE" not in f.read()
    assert media_login.access_for(
        "subsonic", "https://music.example", "alice", password="secret"
    ) == (access, key)


def test_two_certificates_never_share_a_connection():
    mine = media_gate.gate_for("https://music.example", _access(MINE, MY_KEY))
    other = media_gate.gate_for("https://music.example", _access(STRANGER, STRANGERS_KEY))
    assert mine is not other


def test_the_login_page_knows_whether_to_ask_for_one(client, monkeypatch):
    monkeypatch.delenv("SERVER_LOCK", raising=False)
    assert client.get("/health").json()["own_certificate"] is True
    monkeypatch.setattr(client_cert, "CERT_FILE", "/somewhere.pem")
    assert client.get("/health").json()["own_certificate"] is False
    monkeypatch.setattr(client_cert, "CERT_FILE", "")
    monkeypatch.setenv("SERVER_LOCK", "true")
    assert client.get("/health").json()["own_certificate"] is False
