"""core/zip_stream.py - a ZIP file written while it is sent.

Nothing is kept on disk or in memory beyond the piece under way, whatever
the size. The files go in uncompressed: music does not get smaller.
"""

import io
import zipfile
from collections.abc import AsyncGenerator
from contextlib import aclosing


class _Sink(io.RawIOBase):
    """What zipfile writes to; take() hands on what has come since."""

    def __init__(self):
        self._pieces: list[bytes] = []

    def writable(self) -> bool:
        return True

    def write(self, data) -> int:
        self._pieces.append(bytes(data))
        return len(data)

    def take(self) -> bytes:
        taken, self._pieces = b"".join(self._pieces), []
        return taken


async def stream(
    files: AsyncGenerator[tuple[str, int | None, AsyncGenerator[bytes]]],
) -> AsyncGenerator[bytes]:
    """The ZIP of `files`: each its path in there, its size if known, and
    its bytes."""
    sink = _Sink()
    # aclosing: a listener who cancels closes this, and with it the file
    # being read.
    async with aclosing(files):
        with zipfile.ZipFile(sink, "w", zipfile.ZIP_STORED) as archive:
            async for path, size, chunks in files:
                entry = zipfile.ZipInfo(path)
                entry.file_size = size or 0
                # ZIP64 only where the size asks for it or is not known: not
                # every unpacker reads it.
                with archive.open(entry, "w", force_zip64=size is None) as target:
                    async with aclosing(chunks):
                        async for chunk in chunks:
                            target.write(chunk)
                            yield sink.take()
                yield sink.take()
    yield sink.take()
