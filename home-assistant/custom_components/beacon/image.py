"""The cover of what is playing, as a picture a dashboard can show large."""

from homeassistant.components.image import ImageEntity
from homeassistant.config_entries import ConfigEntry
from homeassistant.core import HomeAssistant, callback
from homeassistant.helpers.entity_platform import AddEntitiesCallback
from homeassistant.util import dt as dt_util

from .entity import BeaconEntity


async def async_setup_entry(
    hass: HomeAssistant, entry: ConfigEntry, async_add_entities: AddEntitiesCallback
) -> None:
    async_add_entities([BeaconCover(hass, entry.runtime_data, entry)])


class BeaconCover(BeaconEntity, ImageEntity):
    _attr_name = "Cover"
    _attr_icon = "mdi:album"

    _key = "cover"

    def __init__(self, hass: HomeAssistant, source, entry: ConfigEntry) -> None:
        ImageEntity.__init__(self, hass)
        super().__init__(source, entry, "image")
        self._shown: str | None = None
        self._loaded: tuple[str, bytes, str | None] | None = None

    @property
    def _url(self) -> str | None:
        return self.coordinator.client.image_url(self.coordinator.snapshot)

    @property
    def available(self) -> bool:
        return super().available and self._url is not None

    async def async_added_to_hass(self) -> None:
        self._follow()
        # Before the listener that writes the state.
        self.async_on_remove(self._source.add_listener(self._follow))
        await super().async_added_to_hass()

    @callback
    def _follow(self) -> None:
        """The state is when the picture changed: browsers load it again then."""
        if self._url != self._shown:
            self._shown = self._url
            self._attr_image_last_updated = dt_util.utcnow()

    async def async_image(self) -> bytes | None:
        url = self._url
        if url is None:
            return None
        # Every open dashboard asks for it.
        if self._loaded is None or self._loaded[0] != url:
            content, content_type = await self.coordinator.client.image(url)
            if not content:
                return None
            self._loaded = (url, content, content_type)
        self._attr_content_type = self._loaded[2] or "image/jpeg"
        return self._loaded[1]
