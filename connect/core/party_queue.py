"""Guests' wishes while the host casts: kept by connect and applied to the
cast session's own queue, so they work while the host's window sleeps (see
docs/plans/party-mode-server-side.md, step 4). Without a cast the host's
window keeps them, in src/renderer/src/stores/party.ts - the rules here are
that file's, and have to stay the same.

A request is tied to a position in session.state.queue. connect keeps the
positions current through its own inserts and removals; a queue the host's
window replaces (a reorder, a removal, a song added) is matched back up in
sync_requests().
"""

import time
from dataclasses import dataclass, field

from . import mix_cast
from .session import STATUS_EXTRAS, build_status_dict


class Refusal(Exception):
    """A wish or withdrawal refused on purpose, with the code
    routes/party.py's _REFUSALS turns into a status for the guest -
    the same codes stores/party.ts's PartyRefusal carries."""

    def __init__(self, code: str):
        super().__init__(code)
        self.code = code


class CastOver(Exception):
    """The cast ended while this waited for it: the host's window keeps the
    wishes again."""


def _check_still_cast(party, session) -> None:
    """Must be called holding session.play_lock."""
    if party.host_cast() is not session:
        raise CastOver


@dataclass
class CastRequest:
    id: str
    song_id: str
    guest_id: str
    guest_name: str
    position: int
    requested_at: float = field(default_factory=time.time)
    # For a song the host had queued already: the one it came after then.
    # Withdrawing the wish puts it back there instead of taking it out.
    came_after: str | None = None
    # How many more times that song came up behind it, to tell them apart.
    came_after_copies: int = 0


# Songs that may stand between two wishes, or before the first, for them to
# count as one block: one put back or already settled, a "play next" of the
# host's. A wish further off was carried away by a shuffle or the host, and
# the next guest's does not go behind it.
MAX_GAP = 3


def wish_insert_index(pending: list[CastRequest], guest_id: str, current_index: int) -> int:
    """Where a guest's next wish goes: after every guest's wish of the same
    round or earlier, so wishes take turns - stores/party.ts's
    wishInsertIndex(), line for line."""
    block: list[CastRequest] = []
    last = current_index
    for request in sorted(pending, key=lambda r: r.position):
        if request.position - last - 1 > MAX_GAP:
            break
        block.append(request)
        last = request.position
    seen: dict[str, int] = {}
    my_round = sum(1 for r in block if r.guest_id == guest_id)
    after = current_index
    for request in block:
        round_ = seen.get(request.guest_id, 0)
        seen[request.guest_id] = round_ + 1
        if round_ <= my_round:
            after = request.position
    return after + 1


def sync_requests(party, st) -> None:
    """Brings the requests' positions up to date with a queue someone else
    changed, and lets go of the ones that have been played. A request
    follows its song to the nearest place it still holds; one whose song is
    gone was removed by the host."""
    if party.cast_queue_seen != st.queue:
        taken: set[int] = set()
        kept = []
        for request in sorted(party.cast_requests, key=lambda r: r.position):
            places = [
                p
                for p, song_id in enumerate(st.queue)
                if song_id == request.song_id and p not in taken
            ]
            # A new album may hold it before the song it starts at as well.
            places = [p for p in places if p >= st.queue_index] or places
            if not places:
                continue
            request.position = min(places, key=lambda p: abs(p - request.position))
            taken.add(request.position)
            kept.append(request)
        party.cast_requests = kept
        party.cast_queue_seen = list(st.queue)
    party.cast_requests = [r for r in party.cast_requests if r.position >= st.queue_index]


def settled_index(session) -> int:
    """The last queue position that can no longer change: the current song's,
    or that of the last one the mix has settled on."""
    return mix_cast.settled_range(session)[1]


def _edited(party, session) -> None:
    """After an edit of connect's own: the queue as it now stands is the
    one the positions describe, and a window holding an older one must not
    write it back over the wish. play_seq is what /queue checks for that
    (routes/playback.py's _is_stale_seq), on the same millisecond clock the
    app's own seq uses. A mix asks for its next song long before the current
    one ends, and would play that one past the wish."""
    party.cast_queue_seen = list(session.state.queue)
    session.play_seq = max(session.play_seq, int(time.time() * 1000))
    mix_cast.queue_changed(session)


def _move(party, st, start: int, to: int) -> None:
    """The queue entry at `start` to `to`, and every wish along with it."""
    st.queue.insert(to, st.queue.pop(start))
    for request in party.cast_requests:
        if request.position == start:
            request.position = to
        elif start < request.position <= to:
            request.position -= 1
        elif to <= request.position < start:
            request.position += 1


def _insert(st, index: int, song_id: str) -> None:
    """stores/playback.ts's insertAt() for one song: into the queue, and
    into the unshuffled order right after the song it follows there."""
    before = st.queue[index - 1] if index > 0 else None
    st.queue.insert(index, song_id)
    if not st.original_queue:
        return
    if before is not None and before in st.original_queue:
        st.original_queue.insert(st.original_queue.index(before) + 1, song_id)
    else:
        st.original_queue.append(song_id)


def _original_place(st, position: int) -> int | None:
    """Where the unshuffled order has the queue entry at `position`. A song
    in there more than once is the one that follows what precedes it in the
    queue, as _insert() put it - services/playback/queueOps.ts's
    originalPlace()."""
    song_id, order = st.queue[position], st.original_queue
    places = [i for i, other in enumerate(order) if other == song_id]
    if len(places) > 1:
        for before in reversed(st.queue[:position]):
            for i in places:
                if i > 0 and order[i - 1] == before:
                    return i
    return places[-1] if places else None


def _former_place(st, request: CastRequest) -> int | None:
    """Where the song the request's came after stands now, or None once it
    has gone by."""
    places = [
        p for p in range(request.position + 1, len(st.queue)) if st.queue[p] == request.came_after
    ]
    index = len(places) - 1 - request.came_after_copies
    return places[index] if index >= 0 else None


def waiting_wishes(session) -> list[CastRequest]:
    """The wishes still to come, before the host starts another queue - for
    carry_over() once it is there. Empty unless this is the party's cast."""
    from .party import party

    if not party.enabled or not party.cast_owned or party.host_cast() is not session:
        return []
    sync_requests(party, session.state)
    return [r for r in party.cast_requests if r.position > session.state.queue_index]


def carry_over(session, waiting: list[CastRequest]) -> None:
    """Puts wishes the host's new queue does not hold right after its current
    song, in their order. The host's window does the same for its own
    (stores/party.ts's carryOver()); this is for the ones started elsewhere:
    another window, an app."""
    from .party import party

    st = session.state
    if not waiting or not st.queue:
        return
    # The same queue up to and with the wish: the host has picked a song
    # behind it, and it has gone by.
    before = party.cast_queue_seen or []
    passed = {r.id for r in waiting if st.queue[: r.position + 1] == before[: r.position + 1]}
    sync_requests(party, st)
    done = passed | {r.id for r in party.cast_requests}
    ahead = st.queue[st.queue_index :]
    missing = [r for r in waiting if r.id not in done and r.song_id not in ahead]
    # Not the lists the request came with.
    st.queue, st.original_queue = list(st.queue), list(st.original_queue)
    for index, request in enumerate(missing, st.queue_index + 1):
        _insert(st, index, request.song_id)
        request.position = index
    for request in party.cast_requests:
        if request.position > st.queue_index:
            request.position += len(missing)
    party.cast_requests += missing
    for request in party.cast_requests:
        if request.came_after not in st.queue:
            request.came_after = None  # the host's queue it was from is gone
    party.cast_queue_seen = list(st.queue)


async def wish(party, session, song_id: str, guest_id: str, guest_name: str, request_id: str):
    async with session.play_lock:
        _check_still_cast(party, session)
        st = session.state
        party.own_cast_requests(session)
        sync_requests(party, st)
        playing, settled = mix_cast.settled_range(session)
        pending = [r for r in party.cast_requests if r.position > playing]
        if (
            sum(1 for r in pending if r.guest_id == guest_id)
            >= party.settings.max_pending_per_guest
        ):
            raise Refusal("limit")
        if any(r.song_id == song_id for r in pending):
            raise Refusal("duplicate")

        wanted = wish_insert_index(pending, guest_id, playing)
        # Never in front of a song the mix has settled on.
        index = min(max(wanted, settled + 1), len(st.queue))
        # A song coming up anyway moves forward to where the wish goes, and
        # stays where it is if it comes sooner than that - never queued
        # twice (stores/party.ts's wishEntry()).
        queued = next(
            (p for p in range(playing + 1, len(st.queue)) if st.queue[p] == song_id),
            None,
        )
        came_after, copies = None, 0
        if queued is not None:
            came_after = st.queue[queued - 1]
            copies = st.queue[queued + 1 :].count(came_after)
        if queued is None:
            _insert(st, index, song_id)
            for request in party.cast_requests:
                if request.position >= index:
                    request.position += 1
            position = index
        elif queued > index:
            _move(party, st, queued, index)
            position = index
        else:
            position = queued

        party.cast_requests.append(
            CastRequest(
                id=request_id,
                song_id=song_id,
                guest_id=guest_id,
                guest_name=guest_name,
                position=position,
                came_after=came_after,
                came_after_copies=copies,
            )
        )
        _edited(party, session)
        await session.event_bus.broadcast(build_status_dict(session))


async def withdraw(party, session, request_id: str, guest_id: str) -> None:
    async with session.play_lock:
        _check_still_cast(party, session)
        st = session.state
        party.own_cast_requests(session)
        sync_requests(party, st)
        request = next((r for r in party.cast_requests if r.id == request_id), None)
        # A wish the mix has settled on as next is as good as playing.
        if request is None or request.position <= settled_index(session):
            raise Refusal("not-found")
        if request.guest_id != guest_id:
            raise Refusal("forbidden")
        position = request.position
        party.cast_requests.remove(request)
        if request.came_after is not None:
            # The host's own song: back to where it was, or left where it is
            # once what it came after has gone by.
            back = _former_place(st, request)
            if back is not None:
                _move(party, st, position, back)
        else:
            original = _original_place(st, position)
            if original is not None:
                st.original_queue.pop(original)
            st.queue.pop(position)
            for other in party.cast_requests:
                if other.position > position:
                    other.position -= 1
        _edited(party, session)
        await session.event_bus.broadcast(build_status_dict(session))


def adopt_from_window(party, raw: dict) -> None:
    """The cast has just begun: the wishes the host's window took during
    local playback become connect's, at the positions it named them at
    (its queue is the cast's, see the caller)."""
    party.cast_requests = [
        CastRequest(
            id=str(request.get("id")),
            song_id=str((raw.get("queue") or [])[int(position)].get("id")),
            guest_id=str(request.get("guest_id")),
            guest_name=str(request.get("guest_name")),
            position=int(position),
            came_after=request.get("came_after"),
            came_after_copies=int(request.get("came_after_copies") or 0),
        )
        for position, request in (raw.get("party_requests") or {}).items()
        if str(position).isdigit() and int(position) < len(raw.get("queue") or [])
    ]


def requests_by_position(party) -> dict[str, dict]:
    """The requests in the shape the window's snapshot names them in
    (party_requests), for PartyState.rebuild()."""
    return {
        str(r.position): {
            "id": r.id,
            "guest_id": r.guest_id,
            "guest_name": r.guest_name,
            "came_after": r.came_after,
            "came_after_copies": r.came_after_copies,
        }
        for r in party.cast_requests
    }


def requests_for_window(party) -> list[dict]:
    """What the host's window shows of them in its own queue, and takes
    back once the cast ends (see stores/party.ts's castRequests)."""
    return [
        {
            "id": r.id,
            "position": r.position,
            "guest_id": r.guest_id,
            "guest_name": r.guest_name,
            "requested_at": r.requested_at,
            "came_after": r.came_after,
            "came_after_copies": r.came_after_copies,
        }
        for r in sorted(party.cast_requests, key=lambda r: r.position)
    ]


def _status_extra(session) -> dict:
    """The wishes in the host's cast session status, so the window shows
    them in its queue and takes them back when the cast ends."""
    from .party import party

    if not party.enabled or party.host_cast() is not session or not party.cast_owned:
        return {}
    return {"party_requests": requests_for_window(party)}


STATUS_EXTRAS.append(_status_extra)
