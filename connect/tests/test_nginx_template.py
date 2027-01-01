"""What the Docker image's nginx refuses before it picks a location."""

import re
from pathlib import Path

import pytest

_TEMPLATE = (Path(__file__).parents[2] / "ng.conf.template").read_text()


def _refused(address: str) -> bool:
    [pattern] = re.findall(r'if \(\$request_uri ~\* "(.+)"\) \{', _TEMPLATE)
    # nginx takes one level of backslashes away inside quotes.
    return bool(re.search(pattern.replace("\\\\", "\\"), address, re.IGNORECASE))


@pytest.mark.parametrize(
    "address",
    [
        "/party/../api/health",
        "/party/%2e%2e%2fapi/health",
        "/party/%2E./api/health",
        "/party%2f..%2fapi/health",
        "/rest/..",
        "/rest/..?a=b",
    ],
)
def test_an_address_that_climbs_out_is_refused(address):
    assert _refused(address)


@pytest.mark.parametrize(
    "address",
    [
        "/api/rest/stream.view?id=..%2f..",
        "/api/radio-stream-url?url=http://a/../b",
        "/api/stream/local/a%2Fb..c",
        "/api/stream/local/..a",
        "/assets/index...js",
    ],
)
def test_dots_that_lead_nowhere_are_left_alone(address):
    assert not _refused(address)


def _location(name: str) -> str:
    [block] = re.findall(
        rf"^  location {re.escape(name)} \{{\n(.*?)^  \}}", _TEMPLATE, re.MULTILINE | re.DOTALL
    )
    return block


def test_hashed_files_are_kept_for_good():
    assert 'add_header Cache-Control "public, max-age=31536000, immutable";' in _location(
        "/assets/"
    )


def test_a_missing_asset_is_not_answered_with_the_page():
    # Kept for a year under a script's address, the page would outlive the
    # update that removed the script.
    assets = _location("/assets/")
    assert "try_files $uri =404;" in assets
    assert "always" not in assets


def test_assets_keep_the_headers_the_page_has():
    # An add_header of its own takes away every inherited one.
    page = re.findall(r"add_header X-.*|add_header Content-.*", _location("/"))
    assert page
    assert all(header in _location("/assets/") for header in page)
