"""What every client of Beacon's API shares (api_v1.py)."""

RETRY_SECONDS = 10


class BeaconError(Exception):
    pass


class BeaconAuthError(BeaconError):
    pass
