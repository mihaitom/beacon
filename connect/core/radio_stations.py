"""core/radio_stations.py — self-hosted internet radio stations.

Navidrome/Subsonic already has its own internet radio station management
(getInternetRadioStations.view et al — proxied straight through for a
Subsonic session, see routes/proxy.py); Jellyfin and Plex have no equivalent
concept at all. Rather than leave radio unavailable for their users when the
frontend already has everything needed to manage stations (see
RadioView.vue), connect keeps a station list for each account itself — used
only by the bridged getInternetRadioStations.view et al (media/base.py),
never consulted for a Subsonic session.

In the account's settings.json (core/accounts.py), beside its settings rather
than among them, so a paired desktop app does not get them
(docs/plans/device-link.md).

There used to be one list for everybody, in beacon.json. Nobody knows whose
stations those were, so it stays for good as what every account starts with:
an account without a list of its own is shown that one, and its first change
makes it a list of its own. Nothing writes the common list any more.
"""

import logging
import uuid
from collections.abc import Callable

from core import accounts
from core.store import installation

logger = logging.getLogger("connect.radio_stations")

_KEY = "radio_stations"

#: Server type, address and user name.
Account = tuple[str, str, str]


def common_list() -> list[dict]:
    stations = installation().read().get(_KEY)
    return stations if isinstance(stations, list) else []


def _stations(data: dict) -> list[dict]:
    """An empty list is an account's own too: somebody who deleted every
    station must not get the common ones back."""
    own = data.get(_KEY)
    return own if isinstance(own, list) else common_list()


def _change(account: Account, change: Callable[[list[dict]], bool]) -> bool:
    """Applies `change`, which says whether it changed anything, to the
    account's list. Raises OSError when that cannot be stored."""
    changed = False

    def apply(data: dict) -> None:
        nonlocal changed
        stations = _stations(data)
        changed = change(stations)
        if changed:
            data.setdefault("identity", accounts.identity(*account))
            data[_KEY] = stations

    accounts.settings(*account).update(apply, must_save=True)
    return changed


def list_stations(account: Account) -> list[dict]:
    return _stations(accounts.settings(*account).read())


def create(account: Account, name: str, stream_url: str, home_page_url: str = "") -> dict:
    station = {
        "id": str(uuid.uuid4()),
        "name": name,
        "streamUrl": stream_url,
        "homePageUrl": home_page_url,
    }

    def add(stations: list[dict]) -> bool:
        stations.append(station)
        return True

    _change(account, add)
    logger.info(f"[radio-stations] Created: {name}")
    return station


def update(
    account: Account, station_id: str, name: str, stream_url: str, home_page_url: str = ""
) -> bool:
    """False for a station the account does not have."""

    def edit(stations: list[dict]) -> bool:
        for station in stations:
            if station["id"] == station_id:
                station.update(name=name, streamUrl=stream_url, homePageUrl=home_page_url)
                return True
        return False

    updated = _change(account, edit)
    if updated:
        logger.info(f"[radio-stations] Updated: {station_id}")
    return updated


def delete(account: Account, station_id: str) -> bool:
    """False for a station the account does not have."""

    def remove(stations: list[dict]) -> bool:
        before = len(stations)
        stations[:] = [s for s in stations if s["id"] != station_id]
        return len(stations) < before

    deleted = _change(account, remove)
    if deleted:
        logger.info(f"[radio-stations] Deleted: {station_id}")
    return deleted
