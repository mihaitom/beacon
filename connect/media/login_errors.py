"""media/login_errors.py — why a sign-in against a media server failed.

Every failed check used to reach the login screen as "Media server rejected
the supplied credential", whatever the cause. A server too busy to answer
inside the timeout read exactly like a wrong password, which sent people
retyping a password that was fine.

The reason strings are a contract with the frontend (see
services/connect/errorMessage.ts's loginErrorMessage() and the
`auth.loginFailed.*` i18n keys), matched exactly there, so they are stable
identifiers, not prose. The English `message` is what a caller without the
frontend's translations sees, and the raw cause still goes to the log."""

import json
import socket
import ssl

import httpx

#: The server answered and refused the username, password or token.
REASON_REJECTED = "rejected"
#: The account exists but is not allowed to use the API.
REASON_FORBIDDEN = "forbidden"
#: Connected, but no answer arrived in time - an overloaded or hung server.
REASON_TIMEOUT = "timeout"
#: Nothing accepted the connection: wrong port, server down, no route.
REASON_UNREACHABLE = "unreachable"
#: The host name does not resolve.
REASON_DNS = "dns"
#: The TLS handshake failed, usually an untrusted or expired certificate.
REASON_TLS = "tls"
#: Not something that can be requested at all, e.g. no http(s):// scheme.
REASON_INVALID_URL = "invalid_url"
#: Something answered, but has no API at that path - a wrong address, or a
#: server of a different type than the one picked.
REASON_NOT_FOUND = "not_found"
#: Something answered with what is not this server's API: a web page, most
#: often a reverse proxy's own login page in front of the server.
REASON_UNEXPECTED_RESPONSE = "unexpected_response"
#: 502/503/504 - the server, or the proxy in front of it, says it is not
#: available right now.
REASON_SERVER_UNAVAILABLE = "server_unavailable"
#: Any other 5xx: the server failed on its own side.
REASON_SERVER_ERROR = "server_error"
#: 429, from the server or from a rate limiter in front of it.
REASON_RATE_LIMITED = "rate_limited"
#: Beacon, or its library, takes no login for a few minutes after too many
#: wrong passwords. The one just entered was not looked at and may be right.
REASON_TOO_MANY_TRIES = "too_many_tries"
#: The server's API is older than the one Beacon speaks.
REASON_INCOMPATIBLE = "incompatible"
#: The server does not support the way Beacon signs in (Subsonic's token
#: authentication, which e.g. Navidrome refuses for LDAP accounts).
REASON_AUTH_UNSUPPORTED = "auth_unsupported"
#: Jellyfin has Quick Connect switched off.
REASON_QUICK_CONNECT_DISABLED = "quick_connect_disabled"
#: A login page in front of the server answered instead of the server.
REASON_LOGIN_PAGE = "login_page"
#: The same, although Beacon had an access to get past it.
REASON_ACCESS_REJECTED = "access_rejected"
#: What was entered as access cannot be one, e.g. a reserved header.
REASON_ACCESS_INVALID = "access_invalid"
#: An access is only sent to an https:// address.
REASON_ACCESS_NEEDS_HTTPS = "access_needs_https"
#: A proxy in front of the server lets only clients with a certificate in.
REASON_CERTIFICATE_REQUIRED = "certificate_required"
#: The same, although this login brought one.
REASON_CERTIFICATE_REJECTED = "certificate_rejected"
#: What was chosen as certificate holds none with its key.
REASON_CERTIFICATE_INVALID = "certificate_invalid"
#: Its password is missing or wrong.
REASON_CERTIFICATE_PASSWORD = "certificate_password"
REASON_CERTIFICATE_EXPIRED = "certificate_expired"
#: The login page signed in somebody else than the user name entered.
REASON_OTHER_ACCOUNT = "other_account"
#: No administrator of this Beacon has allowed signing in at this server.
REASON_SERVER_NOT_ALLOWED = "server_not_allowed"
#: plex.tv has not confirmed whose login this is, so nobody knows it is the
#: server it says it is. A new sign-in asks plex.tv.
REASON_PLEX_UNCONFIRMED = "plex_unconfirmed"
#: Anything this can't place.
REASON_UNKNOWN = "unknown"

#: The server never got to judge the login, as opposed to refusing it.
NO_VERDICT = frozenset(
    {
        REASON_TIMEOUT,
        REASON_UNREACHABLE,
        REASON_DNS,
        REASON_TLS,
        REASON_NOT_FOUND,
        REASON_UNEXPECTED_RESPONSE,
        REASON_SERVER_UNAVAILABLE,
        REASON_SERVER_ERROR,
        REASON_RATE_LIMITED,
        REASON_TOO_MANY_TRIES,
        REASON_LOGIN_PAGE,
        REASON_ACCESS_REJECTED,
        REASON_CERTIFICATE_REQUIRED,
        REASON_CERTIFICATE_REJECTED,
    }
)

_MESSAGES = {
    REASON_REJECTED: "Media server rejected the supplied credential",
    REASON_FORBIDDEN: "Media server does not allow this account to sign in",
    REASON_TIMEOUT: "Media server did not respond in time",
    REASON_UNREACHABLE: "Media server could not be reached",
    REASON_DNS: "Media server address could not be resolved",
    REASON_TLS: "Media server's certificate could not be verified",
    REASON_INVALID_URL: "Media server URL is not valid",
    REASON_NOT_FOUND: "No media server API found at this address",
    REASON_UNEXPECTED_RESPONSE: "Address answered, but not like a media server",
    REASON_SERVER_UNAVAILABLE: "Media server is currently unavailable",
    REASON_SERVER_ERROR: "Media server reported an internal error",
    REASON_RATE_LIMITED: "Media server is rate limiting requests",
    REASON_TOO_MANY_TRIES: "Too many wrong passwords, no login is taken for a few minutes",
    REASON_INCOMPATIBLE: "Media server's API version is not compatible",
    REASON_AUTH_UNSUPPORTED: "Media server does not support this sign-in method",
    REASON_QUICK_CONNECT_DISABLED: "Quick Connect is not enabled on this Jellyfin server",
    REASON_LOGIN_PAGE: "A login page is in front of the media server",
    REASON_ACCESS_REJECTED: "The login page in front of the media server refused the access",
    REASON_ACCESS_INVALID: "The access for the login page is not valid",
    REASON_ACCESS_NEEDS_HTTPS: "An access for a login page needs an https:// address",
    REASON_CERTIFICATE_REQUIRED: "The media server probably requires a client certificate",
    REASON_CERTIFICATE_REJECTED: "The media server refused the client certificate",
    REASON_CERTIFICATE_INVALID: "The files hold no certificate with its private key",
    REASON_CERTIFICATE_PASSWORD: "The certificate's password is missing or wrong",
    REASON_CERTIFICATE_EXPIRED: "The client certificate has expired",
    REASON_OTHER_ACCOUNT: "The login page signs in a different user",
    REASON_SERVER_NOT_ALLOWED: "This Beacon does not allow signing in at this server yet",
    REASON_PLEX_UNCONFIRMED: "Plex has to confirm this account, please sign in again",
    REASON_UNKNOWN: "Sign-in failed",
}

# Only the first of these is the caller's own fault; the rest are 502/504 as
# a gateway reports a failure of the server behind it.
_STATUS = {
    REASON_REJECTED: 401,
    REASON_FORBIDDEN: 403,
    REASON_SERVER_NOT_ALLOWED: 403,
    REASON_PLEX_UNCONFIRMED: 401,
    REASON_INVALID_URL: 400,
    REASON_ACCESS_INVALID: 400,
    REASON_ACCESS_NEEDS_HTTPS: 400,
    REASON_CERTIFICATE_INVALID: 400,
    REASON_CERTIFICATE_PASSWORD: 400,
    REASON_CERTIFICATE_EXPIRED: 400,
    REASON_OTHER_ACCOUNT: 400,
    REASON_TIMEOUT: 504,
}

# Subsonic API error codes (subsonic.org/pages/api.jsp, plus OpenSubsonic's
# 41-44).
_SUBSONIC_REASONS = {
    20: REASON_INCOMPATIBLE,  # client must upgrade
    30: REASON_INCOMPATIBLE,  # server must upgrade
    40: REASON_REJECTED,  # wrong username or password
    41: REASON_AUTH_UNSUPPORTED,  # token authentication not supported
    42: REASON_AUTH_UNSUPPORTED,  # authentication mechanism not supported
    44: REASON_REJECTED,  # invalid API key
    50: REASON_FORBIDDEN,  # user not authorized
}


# How Beacon's library says it (library/internal/subsonic/server.go). The code
# is a wrong password's, which is what other apps make something of.
TOO_MANY_TRIES_TEXT = "too many wrong passwords"


class SubsonicError(RuntimeError):
    """A Subsonic response with status "failed" - from a server, or from one
    of the bridges for the client (media/bridge.py's handle()). `code` is
    None when the body was not a Subsonic response at all."""

    def __init__(self, code: int | None, message: str):
        super().__init__(f"Subsonic Error {code}: {message}")
        self.code = code
        self.message = message


class LoginFailed(Exception):
    """Raised by the login checks; main.py turns it into the response the
    login screen reads."""

    def __init__(self, reason: str, detail: str = "", internal: bool = False):
        super().__init__(f"{reason}: {detail}" if detail else reason)
        self.reason = reason
        self.detail = detail
        # About the internal address entered on the login page, not the one
        # signed in with.
        self.internal = internal

    @property
    def status_code(self) -> int:
        return _STATUS.get(self.reason, 502)

    @property
    def message(self) -> str:
        return _MESSAGES[self.reason]

    def body(self) -> dict:
        body = {"detail": self.message, "error": "login_failed", "reason": self.reason}
        if self.internal:
            body["address"] = "internal"
        return body


def _causes(error: BaseException):
    """The error and everything it was raised from - httpx wraps httpcore,
    which wraps the socket or ssl error that actually says what happened."""
    seen = set()
    while error is not None and id(error) not in seen:
        seen.add(id(error))
        yield error
        error = error.__cause__ or error.__context__


# What a server says that misses a client certificate or does not like it. With
# TLS 1.3 that arrives after the handshake, as a failed read. Up to TLS 1.2 a
# missing one is a plain handshake failure, which can have other causes too:
# the message only says "probably".
_CERTIFICATE_ALERTS = (
    "ALERT_CERTIFICATE_REQUIRED",
    "ALERT_HANDSHAKE_FAILURE",
    "ALERT_BAD_CERTIFICATE",
    "ALERT_UNKNOWN_CA",
    "ALERT_CERTIFICATE_EXPIRED",
    "ALERT_CERTIFICATE_REVOKED",
    "ALERT_CERTIFICATE_UNKNOWN",
    "ALERT_UNSUPPORTED_CERTIFICATE",
)


def _wants_certificate(error: BaseException) -> bool:
    return any(
        alert in str(cause).upper().replace(" ", "_")
        for cause in _causes(error)
        for alert in _CERTIFICATE_ALERTS
    )


def _connect_reason(error: BaseException) -> str:
    for cause in _causes(error):
        if isinstance(cause, ssl.SSLError):
            return REASON_TLS
        if isinstance(cause, socket.gaierror):
            return REASON_DNS
    # httpcore re-raises some of these with only the text of the original.
    text = str(error)
    if "CERTIFICATE_VERIFY_FAILED" in text or "SSL" in text:
        return REASON_TLS
    if any(
        marker in text
        for marker in (
            "Name or service not known",
            "nodename nor servname",
            "getaddrinfo failed",
            "Temporary failure in name resolution",
            "No address associated with hostname",
        )
    ):
        return REASON_DNS
    return REASON_UNREACHABLE


def _status_reason(status: int) -> str:
    if status == 401:
        return REASON_REJECTED
    if status == 403:
        return REASON_FORBIDDEN
    if status in (404, 405):
        return REASON_NOT_FOUND
    if status == 429:
        return REASON_RATE_LIMITED
    if status in (502, 503, 504):
        return REASON_SERVER_UNAVAILABLE
    if status >= 500:
        return REASON_SERVER_ERROR
    return REASON_UNKNOWN


def is_login_page(response: httpx.Response) -> bool:
    """Whether a login page answered a request that followed redirects: it
    ended on another host, or was turned away with a web page. A page at the
    address itself is more likely a wrong address."""
    html = response.headers.get("content-type", "").lower().startswith("text/html")
    if not html:
        return False
    if response.status_code in (401, 403):
        return True
    asked = response.history[0].request.url.host if response.history else None
    return asked is not None and asked != response.url.host


def json_answer(response: httpx.Response):
    """The parsed body. Raises LoginFailed if it is a login page's."""
    try:
        return response.json()
    except ValueError as e:
        if is_login_page(response):
            raise LoginFailed(REASON_LOGIN_PAGE, response.url.host) from e
        raise


def classify_login_error(error: BaseException) -> str:
    """One of the REASON_* constants for anything a login check can raise."""
    if isinstance(error, LoginFailed):
        return error.reason
    if isinstance(error, SubsonicError):
        if error.code is None:
            return REASON_UNEXPECTED_RESPONSE
        if error.message.startswith(TOO_MANY_TRIES_TEXT):
            return REASON_TOO_MANY_TRIES
        return _SUBSONIC_REASONS.get(error.code, REASON_UNKNOWN)
    if isinstance(error, httpx.HTTPStatusError):
        # Set by connect's own gate (core/media_gate.py), which knows better
        # than a status code what went wrong behind it.
        reason = error.response.headers.get("x-beacon-gate-reason")
        if reason in _MESSAGES:
            return reason
        if is_login_page(error.response):
            return REASON_LOGIN_PAGE
        # nginx lets the handshake pass and says it in a page.
        if error.response.status_code == 400 and b"SSL certificate" in error.response.content:
            return REASON_CERTIFICATE_REQUIRED
        return _status_reason(error.response.status_code)
    # Before ConnectError's parent: a timeout is a TransportError too.
    if isinstance(error, httpx.TimeoutException):
        return REASON_TIMEOUT
    if isinstance(error, (httpx.InvalidURL, httpx.UnsupportedProtocol)):
        return REASON_INVALID_URL
    # httpx's async client lets an ssl error while reading through as it is.
    if isinstance(error, (httpx.TransportError, ssl.SSLError)) and _wants_certificate(error):
        return REASON_CERTIFICATE_REQUIRED
    if isinstance(error, (httpx.ConnectError, ssl.SSLError)):
        return _connect_reason(error)
    if isinstance(error, httpx.TooManyRedirects):
        return REASON_UNEXPECTED_RESPONSE
    if isinstance(error, httpx.TransportError):
        return REASON_UNREACHABLE
    # A body that isn't JSON, or JSON without the fields the API promises.
    if isinstance(error, (json.JSONDecodeError, KeyError, TypeError)):
        return REASON_UNEXPECTED_RESPONSE
    return REASON_UNKNOWN


def login_failed(error: BaseException) -> LoginFailed:
    if isinstance(error, LoginFailed):
        return error
    return LoginFailed(classify_login_error(error), str(error))
