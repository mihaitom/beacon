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
