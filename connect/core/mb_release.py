"""core/mb_release.py - reading a release as MusicBrainz answers it: its
credits, types and tracks."""

from collections import Counter
from dataclasses import dataclass, field


@dataclass(frozen=True)
class Track:
    id: str
    disc: int
    position: int
    # As printed: "A1" on a record.
    number: str
    title: str
    artist: str
    # In seconds, 0 where MusicBrainz does not know it.
    length: float
    recording: str
    medium: dict = field(repr=False, compare=False)
    raw: dict = field(repr=False, compare=False)


VARIOUS_ARTISTS = "89ad4ac3-39f7-470e-963a-56509c546377"
# MusicBrainz' names for what has none. Written into a file they would read
# as if they were one.
_PLACEHOLDERS = frozenset(
    [
        "[unknown]",
        "[none]",
        "[untitled]",
        "[no artist]",
        "[no label]",
        "[anonymous]",
        "[traditional]",
        "[data track]",
        "[data]",
    ]
)


def value_of(value) -> str:
    text = value.strip() if isinstance(value, str) else ""
    return "" if text.casefold() in _PLACEHOLDERS else text


def credit_of(entity: dict) -> list[dict]:
    return [part for part in entity.get("artist-credit") or [] if isinstance(part, dict)]


def credit_name(part: dict) -> str:
    return part.get("name") or (part.get("artist") or {}).get("name") or ""


def printed(credit: list[dict]) -> str:
    return "".join(credit_name(p) + (p.get("joinphrase") or "") for p in credit).strip()


def playable(medium: dict) -> list[dict]:
    """The medium's own tracks. MusicBrainz lists data tracks apart from
    them, but older entries name one "[data track]" instead."""
    return [
        track
        for track in medium.get("tracks") or []
        if (track.get("title") or "").strip().casefold() not in ("[data track]", "[data]")
    ]


def tracks_of(release: dict) -> list[Track]:
    """Every track a file could be, in order. The hidden track before the
    first is one, at position 0. Data tracks are not, and neither are videos,
    unless the release is nothing else: the DVD beside a CD repeats its
    titles."""
    tracks = []
    videos = set()
    for index, medium in enumerate(release.get("media") or [], 1):
        disc = medium.get("position") or index
        pregap = medium.get("pregap")
        for raw in ([pregap] if isinstance(pregap, dict) else []) + playable(medium):
            recording = raw.get("recording") or {}
            length = raw.get("length") or recording.get("length") or 0
            credit = credit_of(raw) or credit_of(recording) or credit_of(release)
            track = Track(
                id=raw.get("id") or "",
                disc=disc,
                position=0 if raw is pregap else raw.get("position") or 0,
                number=str(raw.get("number") or raw.get("position") or 0),
                title=(raw.get("title") or recording.get("title") or "").strip(),
                artist=printed(credit),
                length=length / 1000,
                recording=recording.get("id") or "",
                medium=medium,
                raw=raw,
            )
            tracks.append(track)
            if recording.get("video"):
                videos.add(track.id)
    return [t for t in tracks if t.id not in videos] or tracks


def ripped_from(release: dict) -> bool:
    """Whether files are likely from it, by its medium: of two editions that
    fit alike the CD or the download, not the first pressing on vinyl."""
    formats = [m.get("format") or "" for m in release.get("media") or []]
    return bool(formats) and all("CD" in f or f == "Digital Media" for f in formats)


def formats_of(release: dict) -> str:
    """ "2×CD + DVD"."""
    counted = Counter(medium.get("format") or "" for medium in release.get("media") or [])
    counted.pop("", None)
    return " + ".join(f"{n}×{name}" if n > 1 else name for name, n in counted.items())


def labels_of(release: dict) -> tuple[list[str], list[str]]:
    """(labels, catalogue numbers), each once."""
    info = [entry for entry in release.get("label-info") or [] if isinstance(entry, dict)]
    labels = [value_of((entry.get("label") or {}).get("name")) for entry in info]
    numbers = [value_of(entry.get("catalog-number")) for entry in info]
    return once(labels), once(numbers)


def once(values: list[str]) -> list[str]:
    return list(dict.fromkeys(value for value in values if value))


def is_various(release: dict) -> bool:
    return any((p.get("artist") or {}).get("id") == VARIOUS_ARTISTS for p in credit_of(release))


def track_count(release: dict) -> int:
    tracks = tracks_of(release)
    if tracks:
        return sum(1 for t in tracks if t.position > 0)
    media = release.get("media") or []
    return release.get("track-count") or sum(m.get("track-count") or 0 for m in media)


def types_of(release: dict) -> list[str]:
    """The primary type, then the secondary ones: "Album", "Live"."""
    group = release.get("release-group") or {}
    return once([group.get("primary-type"), *(group.get("secondary-types") or [])])


def countries_of(release: dict) -> list[str]:
    """Everywhere it came out: one release can have several countries."""
    events = release.get("release-events") or []
    areas = [(event.get("area") or {}) for event in events if isinstance(event, dict)]
    codes = [code for area in areas for code in area.get("iso-3166-1-codes") or []]
    return once(codes) or once([release.get("country")])


_PRIMARY_TYPES = ("Album", "EP", "Single")


def is_own_album(release: dict) -> bool:
    """Neither by various artists nor a compilation, live album or the like."""
    group = release.get("release-group") or {}
    return bool(
        group.get("id")
        and group.get("primary-type") in _PRIMARY_TYPES
        and not group.get("secondary-types")
        and release.get("status") in (None, "Official")
        and not is_various(release)
    )


def type_rank(release: dict) -> int:
    primary = (release.get("release-group") or {}).get("primary-type")
    return _PRIMARY_TYPES.index(primary) if primary in _PRIMARY_TYPES else len(_PRIMARY_TYPES)


def date_of(release: dict) -> str:
    return release.get("date") or "9999"


def groups_of(releases: list[dict]) -> list[str]:
    return once([(release.get("release-group") or {}).get("id") or "" for release in releases])
