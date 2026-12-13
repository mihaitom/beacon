"""start-library.sh, the image's decisions about Beacon's own library: when
it starts, and which proxies nginx takes the client's address from. The
last one decides whether a ban on failed /rest/ logins hits the right
address."""

import subprocess
from pathlib import Path

import pytest

SCRIPT = Path(__file__).resolve().parents[2] / "start-library.sh"


def _run(snippet: str, env: dict[str, str] | None = None) -> subprocess.CompletedProcess:
    return subprocess.run(
        ["sh", "-c", f'. "{SCRIPT}"; {snippet}'],
        env={"PATH": "/usr/bin:/bin", **(env or {})},
        capture_output=True,
        text=True,
        check=False,
    )


def _mountinfo(tmp_path: Path, *mount_points: str) -> Path:
    path = tmp_path / "mountinfo"
    path.write_text(
        "".join(
            f"{i} 1 0:{i} / {mp} rw,relatime - ext4 /dev/sda{i} rw\n"
            for i, mp in enumerate(("/", *mount_points), start=20)
        )
    )
    return path


@pytest.mark.parametrize(
    ("mount_point", "mounted"),
    [
        ("/music", True),
        ("/music/rock", True),
        ("/musicbox", False),
        ("/data", False),
        # mountinfo escapes a space as \040: a different folder.
        ("/music\\040videos", False),
    ],
)
def test_only_a_mount_at_or_below_music_counts(tmp_path, mount_point, mounted):
    r = _run(f'music_mounted "{_mountinfo(tmp_path, mount_point)}"')
    assert (r.returncode == 0) is mounted


@pytest.mark.parametrize(
    ("env", "reason"),
    [
        ({}, ""),
        # Another server named runs beside the library, on the login page.
        ({"SERVER_URL": "https://navidrome.example"}, ""),
        ({"NAVIDROME_INTERNAL_URL": "http://navidrome:4533"}, ""),
        ({"JELLYFIN_INTERNAL_URL": "http://jellyfin:8096"}, ""),
        ({"SERVER_LOCK": "False"}, ""),
        # Locked to another server: that one only.
        ({"SERVER_LOCK": "true"}, "SERVER_LOCK=true"),
        ({"SERVER_LOCK": "On"}, "SERVER_LOCK=On"),
    ],
)
def test_only_a_login_locked_to_another_server_keeps_the_library_off(env, reason):
    assert _run("library_held_back_by", env).stdout.strip() == reason


def test_trusted_proxies_become_nginx_real_ip_lines():
    r = _run(
        "library_real_ip_from",
        {"TRUSTED_PROXIES": "10.0.0.0/8, 2001:db8::/32,proxy.lan,1.2.3.4;deny all"},
    )
    assert r.stdout.splitlines() == [
        "  set_real_ip_from 10.0.0.0/8;",
        "  set_real_ip_from 2001:db8::/32;",
    ]


def test_without_trusted_proxies_only_loopback_is_believed():
    assert _run("library_real_ip_from").stdout.splitlines() == [
        "  set_real_ip_from 127.0.0.1/32;",
        "  set_real_ip_from ::1/128;",
    ]
