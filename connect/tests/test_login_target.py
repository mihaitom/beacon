"""Tests for media/login_target.py - where a login page may send connect."""

import socket

import pytest

from media import login_target
from media.login_errors import LoginFailed


@pytest.mark.parametrize(
    "url",
    [
        "http://169.254.169.254/latest",
        "http://[fe80::1]:4533",
        "http://[fd00:ec2::254]",
        "http://100.100.100.200",
        "http://0.0.0.0:7071",
        "http://[::ffff:169.254.169.254]",
        "http://[::ffff:100.100.100.200]",
        "http://224.0.0.1",
    ],
)
def test_the_link_local_range_and_metadata_services_are_never_asked(url):
    with pytest.raises(LoginFailed) as e:
        login_target.check(url, internal=True)
    assert (e.value.reason, e.value.internal) == ("invalid_url", True)


@pytest.mark.parametrize(
    "url",
    ["http://127.0.0.1:4533", "http://192.168.1.5:4533", "https://[fd12::5]", "http://10.0.0.2"],
)
def test_this_machine_and_the_home_network_are_where_servers_are(url):
    login_target.check(url)


def test_a_name_is_judged_by_what_it_resolves_to(monkeypatch):
    def resolve(host, *args, **kwargs):
        address = "169.254.169.254" if host == "metadata.example" else "192.168.1.5"
        return [(socket.AF_INET, socket.SOCK_STREAM, 6, "", (address, 0))]

    monkeypatch.setattr(login_target.socket, "getaddrinfo", resolve)
    with pytest.raises(LoginFailed):
        login_target.check("http://metadata.example")
    login_target.check("http://navidrome.example")


def test_a_name_that_resolves_nowhere_is_left_to_the_login():
    login_target.check("http://no-such-host.invalid:4533")


def test_config_refuses_a_metadata_address(client, default_session):
    r = client.post("/config", json={"url": "http://169.254.169.254", "credential": "x"})
    assert (r.status_code, r.json()["reason"]) == (400, "invalid_url")
    assert default_session.media.base_url == ""


def test_config_refuses_one_as_the_internal_address(client):
    r = client.post(
        "/config",
        json={"url": "http://nav:4533", "credential": "x", "internal_url": "http://[fe80::1]"},
    )
    assert (r.status_code, r.json()["reason"], r.json()["address"]) == (
        400,
        "invalid_url",
        "internal",
    )


def test_config_refuses_a_port_that_is_none(client):
    r = client.post(
        "/config",
        json={"url": "http://nav:4533", "credential": "x", "internal_url": "http://nav:999999"},
    )
    assert (r.json()["reason"], r.json()["address"]) == ("invalid_url", "internal")
