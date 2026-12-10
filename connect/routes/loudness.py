"""routes/loudness.py - GET /loudness/{song_id}

The measured loudness of a song that comes without ReplayGain (Deezer
previews, external sources), for the app to work out its gain the way it
does for a tagged song. See core/loudness.py.
"""

from fastapi import APIRouter, Depends

from core import loudness
from core.auth import require_token
from core.session import require_authenticated_session

router = APIRouter(
    prefix="/loudness",
    dependencies=[Depends(require_token), Depends(require_authenticated_session)],
)


@router.get("/{song_id}")
async def get_loudness(song_id: str) -> dict:
    """{"replayGain": {"trackGain", "trackPeak"}} in OpenSubsonic's shape,
    or {} for a song that is not measured here or could not be."""
    gain = await loudness.measure(song_id)
    if gain is None:
        return {}
    return {"replayGain": {"trackGain": gain.track_gain, "trackPeak": gain.track_peak}}
