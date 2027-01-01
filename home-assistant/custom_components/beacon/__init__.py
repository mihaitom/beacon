"""Beacon: control Beacon, the desktop app or a server's casts, from Home Assistant."""

from homeassistant.config_entries import SOURCE_IMPORT, ConfigEntry
from homeassistant.const import Platform
from homeassistant.core import HomeAssistant
from homeassistant.exceptions import ConfigEntryAuthFailed
from homeassistant.helpers import issue_registry as ir
from homeassistant.helpers.aiohttp_client import async_get_clientsession

from . import dashboard
from .api_v1 import BeaconV1Client
from .const import API_V1, CONF_API, CONF_KEY, CONF_SHOW_DASHBOARD, CONF_URL, DOMAIN
from .coordinator import BeaconCoordinator
from .entity import is_active
from .hub import get_hub

PLATFORMS = [
    Platform.MEDIA_PLAYER,
    Platform.SELECT,
    Platform.SWITCH,
    Platform.BUTTON,
    Platform.IMAGE,
    Platform.SENSOR,
]
ACTIVE_UNIQUE_ID = "active"


async def async_setup_entry(hass: HomeAssistant, entry: ConfigEntry) -> bool:
    hub = get_hub(hass)

    if is_active(entry):
        hub.entry = entry
        entry.runtime_data = hub
        await hass.config_entries.async_forward_entry_setups(entry, PLATFORMS)
        _apply_dashboard(hass, entry)
        # The options also hold the pinned instance, which changes without a
        # reload; the dashboard switch is the only one that needs acting on.
        entry.async_on_unload(entry.add_update_listener(_options_updated))
        entry.async_on_unload(lambda: dashboard.remove(hass))
        return True

    # The repair the 0.2 integration raised for the retired key has no fix
    # flow any more; the reauth below took its place.
    ir.async_delete_issue(hass, DOMAIN, f"integration_key_{entry.entry_id}")
    if entry.data.get(CONF_API) != API_V1:
        # Made with Beacon's retired Home automation key, which no Beacon
        # accepts any more: Home Assistant asks for a device key instead.
        raise ConfigEntryAuthFailed("This entry uses Beacon's retired Home automation key")

    client = make_client(hass, entry.data)
    coordinator = BeaconCoordinator(hass, client, entry)
    entry.runtime_data = coordinator
    await hass.config_entries.async_forward_entry_setups(entry, PLATFORMS)
    coordinator.start()
    hub.add(entry, coordinator)
    entry.async_on_unload(coordinator.stop)
    entry.async_on_unload(lambda: hub.remove(entry.entry_id))

    # The active Beacon is an entry of its own, created with the first
    # instance so there is nothing extra to set up.
    if not any(e.unique_id == ACTIVE_UNIQUE_ID for e in hass.config_entries.async_entries(DOMAIN)):
        hass.async_create_task(
            hass.config_entries.flow.async_init(DOMAIN, context={"source": SOURCE_IMPORT})
        )
    return True


def make_client(hass: HomeAssistant, data: dict) -> BeaconV1Client:
    return BeaconV1Client(async_get_clientsession(hass), data[CONF_URL], data[CONF_KEY])


def _apply_dashboard(hass: HomeAssistant, entry: ConfigEntry) -> None:
    if entry.options.get(CONF_SHOW_DASHBOARD, True):
        dashboard.register(hass)
    else:
        dashboard.remove(hass)


async def _options_updated(hass: HomeAssistant, entry: ConfigEntry) -> None:
    _apply_dashboard(hass, entry)


async def async_unload_entry(hass: HomeAssistant, entry: ConfigEntry) -> bool:
    return await hass.config_entries.async_unload_platforms(entry, PLATFORMS)
