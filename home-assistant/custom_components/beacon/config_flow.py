"""Set up by hand (address and key) or from the mDNS announcement, always
with a device key and the app API (api_v1.py). An entry made with Beacon's
retired Home automation key comes back here as a reauth."""

from collections.abc import Mapping
from typing import Any

import voluptuous as vol
from homeassistant.config_entries import (
    ConfigEntry,
    ConfigFlow,
    ConfigFlowResult,
    OptionsFlow,
)
from homeassistant.const import CONF_HOST, CONF_PORT
from homeassistant.core import HomeAssistant, callback
from homeassistant.helpers.aiohttp_client import async_get_clientsession
from homeassistant.helpers.service_info.zeroconf import ZeroconfServiceInfo
from yarl import URL

from .api import BeaconAuthError, BeaconError
from .api_v1 import BeaconV1Client
from .const import (
    API_V1,
    CONF_ACTIVE,
    CONF_API,
    CONF_INSTANCE_ID,
    CONF_KEY,
    CONF_SHOW_DASHBOARD,
    CONF_URL,
    DOMAIN,
)

# The desktop app's port when it was given a fixed one in the guide.
DEFAULT_PORT = 7071


def is_device_key(key: str) -> bool:
    return "." in key.strip()


async def check_device_key(hass: HomeAssistant, url: str, key: str) -> str | None:
    """None, or the form error for why this key will not do."""
    if not is_device_key(key):
        # The retired Home automation key had no dot; telling it apart says
        # where the right key comes from instead of just "not accepted".
        return "old_key"
    try:
        me = await BeaconV1Client(async_get_clientsession(hass), url, key.strip()).me()
    except BeaconAuthError:
        return "invalid_auth"
    except BeaconError:
        return "cannot_connect"
    return None if "control" in me.get("scopes", []) else "no_control"


def address_of(url: str) -> tuple[str, int]:
    parsed = URL(url if "://" in url else f"http://{url}")
    return parsed.host or "", parsed.explicit_port or DEFAULT_PORT


def base_url(url: str) -> str:
    url = url.strip().rstrip("/")
    return url if "://" in url else f"http://{url}"


class BeaconConfigFlow(ConfigFlow, domain=DOMAIN):
    VERSION = 1

    @staticmethod
    @callback
    def async_get_options_flow(config_entry: ConfigEntry) -> OptionsFlow:
        return BeaconOptionsFlow()

    @classmethod
    @callback
    def async_supports_options_flow(cls, config_entry: ConfigEntry) -> bool:
        # Only the active Beacon has options: whether its dashboard shows.
        return bool(config_entry.data.get(CONF_ACTIVE))

    def __init__(self) -> None:
        self._host: str | None = None
        self._port: int | None = None
        self._instance_id: str | None = None
        self._name = "Beacon"

    async def async_step_import(
        self, import_data: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """The active Beacon (hub.py), created by the first instance."""
        await self.async_set_unique_id("active")
        self._abort_if_unique_id_configured()
        return self.async_create_entry(title="Beacon (active)", data={CONF_ACTIVE: True})

    async def async_step_user(self, user_input: dict[str, Any] | None = None) -> ConfigFlowResult:
        errors: dict[str, str] = {}
        if user_input is not None:
            url, key = base_url(user_input[CONF_URL]), user_input[CONF_KEY].strip()
            host, _ = address_of(url)
            error = await check_device_key(self.hass, url, key)
            if error:
                errors["base"] = error
            else:
                data = {CONF_URL: url, CONF_KEY: key, CONF_API: API_V1}
                await self.async_set_unique_id(url)
                self._abort_if_unique_id_configured()
                # Not plain "Beacon": that is the active Beacon's device (hub.py).
                return self.async_create_entry(title=f"Beacon on {host}", data=data)
        return self.async_show_form(
            step_id="user",
            data_schema=vol.Schema({vol.Required(CONF_URL): str, vol.Required(CONF_KEY): str}),
            errors=errors,
        )

    async def async_step_zeroconf(self, discovery_info: ZeroconfServiceInfo) -> ConfigFlowResult:
        instance_id = discovery_info.properties.get("id")
        if not instance_id:
            return self.async_abort(reason="not_supported")
        self._host = str(discovery_info.ip_address)
        self._port = discovery_info.port
        if not discovery_info.properties.get("api"):
            return self.async_abort(reason="update_beacon")
        self._instance_id = instance_id
        self._name = discovery_info.name.split("._beacon._tcp")[0]
        await self.async_set_unique_id(instance_id)
        # Already set up: follow a changed port or address, which is the
        # point of the announcement. Home Assistant reloads the entry itself
        # when this changes its data.
        self._abort_if_unique_id_configured(updates={CONF_URL: f"http://{self._host}:{self._port}"})
        self.context["title_placeholders"] = {"name": self._name}
        return await self.async_step_zeroconf_confirm()

    async def async_step_zeroconf_confirm(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        errors: dict[str, str] = {}
        if user_input is not None:
            key = user_input[CONF_KEY].strip()
            url = f"http://{self._host}:{self._port}"
            error = await check_device_key(self.hass, url, key)
            data = {CONF_URL: url, CONF_KEY: key, CONF_API: API_V1}
            if error:
                errors["base"] = error
            else:
                return self.async_create_entry(
                    title=self._name, data={**data, CONF_INSTANCE_ID: self._instance_id}
                )
        return self.async_show_form(
            step_id="zeroconf_confirm",
            data_schema=vol.Schema({vol.Required(CONF_KEY): str}),
            description_placeholders={"name": self._name, "host": f"{self._host}:{self._port}"},
            errors=errors,
        )

    async def async_step_reauth(self, entry_data: Mapping[str, Any]) -> ConfigFlowResult:
        return await self.async_step_reauth_confirm()

    async def async_step_reauth_confirm(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """The same Beacon, with a device key: the entry keeps its entities
        and their ids, only how it reaches Beacon changes."""
        entry = self._get_reauth_entry()
        errors: dict[str, str] = {}
        if user_input is not None:
            url, key = base_url(user_input[CONF_URL]), user_input[CONF_KEY].strip()
            error = await check_device_key(self.hass, url, key)
            if error:
                errors["base"] = error
            else:
                data = {CONF_URL: url, CONF_KEY: key, CONF_API: API_V1}
                if entry.data.get(CONF_INSTANCE_ID):
                    data[CONF_INSTANCE_ID] = entry.data[CONF_INSTANCE_ID]
                return self.async_update_reload_and_abort(entry, data=data)
        # An entry from the old key has host and port instead of an address.
        address = entry.data.get(CONF_URL) or (
            f"http://{entry.data.get(CONF_HOST)}:{entry.data.get(CONF_PORT)}"
        )
        return self.async_show_form(
            step_id="reauth_confirm",
            data_schema=vol.Schema(
                {vol.Required(CONF_URL, default=address): str, vol.Required(CONF_KEY): str}
            ),
            description_placeholders={"name": entry.title},
            errors=errors,
        )


class BeaconOptionsFlow(OptionsFlow):
    async def async_step_init(self, user_input: dict[str, Any] | None = None) -> ConfigFlowResult:
        if user_input is not None:
            # Merged, not replaced: the options also hold the pinned instance.
            return self.async_create_entry(data={**self.config_entry.options, **user_input})
        return self.async_show_form(
            step_id="init",
            data_schema=vol.Schema(
                {
                    vol.Required(
                        CONF_SHOW_DASHBOARD,
                        default=self.config_entry.options.get(CONF_SHOW_DASHBOARD, True),
                    ): bool
                }
            ),
        )
