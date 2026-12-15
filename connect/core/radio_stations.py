"""core/radio_stations.py — self-hosted internet radio stations.

Navidrome/Subsonic already has its own internet radio station management
(getInternetRadioStations.view et al — proxied straight through for a
Subsonic session, see routes/proxy.py); Jellyfin has no equivalent concept
at all. Rather than leave radio unavailable for Jellyfin users when the
frontend already has everything needed to manage stations (see
RadioView.vue), connect hosts its own small station list itself — used only
by media/jellyfin_bridge.py's bridged getInternetRadioStations.view et al,
never consulted for a Subsonic session.

Persisted in beacon.json (core/store.py) — CONNECT_DATA_DIR survives Electron app updates
(the packaged binary's own folder gets replaced wholesale) and Docker
container recreation (mounted volume).
"""

import logging
import uuid

from core.store import installation

logger = logging.getLogger("connect.radio_stations")

_KEY = "radio_stations"


def _load() -> list[dict]:
    stations = installation().read().get(_KEY)
    return stations if isinstance(stations, list) else []


def _save(stations: list[dict]) -> None:
    installation().update(lambda data: data.update({_KEY: stations}), must_save=True)


def list_stations() -> list[dict]:
    return _load()


def create(name: str, stream_url: str, home_page_url: str = "") -> dict:
    stations = _load()
    station = {
        "id": str(uuid.uuid4()),
        "name": name,
        "streamUrl": stream_url,
        "homePageUrl": home_page_url,
    }
    stations.append(station)
    _save(stations)
    logger.info(f"[radio-stations] Created: {name}")
    return station


def update(station_id: str, name: str, stream_url: str, home_page_url: str = "") -> bool:
    stations = _load()
    for station in stations:
        if station["id"] == station_id:
            station["name"] = name
            station["streamUrl"] = stream_url
            station["homePageUrl"] = home_page_url
            _save(stations)
            logger.info(f"[radio-stations] Updated: {station_id}")
            return True
    return False


def delete(station_id: str) -> bool:
    stations = _load()
    remaining = [s for s in stations if s["id"] != station_id]
    if len(remaining) == len(stations):
        return False
    _save(remaining)
    logger.info(f"[radio-stations] Deleted: {station_id}")
    return True
