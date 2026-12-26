"""A setting that follows the account has to be decided on for a paired desktop
app too: one missing from LINKED_FIELDS is simply not shared, and nobody is
told."""

import re
from pathlib import Path

from core.account_settings import LINKED_FIELDS, NOT_LINKED_FIELDS

PAYLOAD = Path(__file__).parents[2] / "src/renderer/src/services/connect/accountSettings.ts"


def test_every_account_setting_is_shared_or_deliberately_not():
    body = PAYLOAD.read_text().split("interface AccountSettingsPayload {")[1].split("\n}")[0]
    settings = set(re.findall(r"^  (\w+)\??:", body, re.MULTILINE))
    assert settings == LINKED_FIELDS | NOT_LINKED_FIELDS
    assert not LINKED_FIELDS & NOT_LINKED_FIELDS
