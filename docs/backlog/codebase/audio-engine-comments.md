# audioEngine.ts: comments longer than the code

**Status:** open, small. Found 2026-12-09.

`src/renderer/src/services/audioEngine.ts` is 1592 lines, 864 of them
comments (54 %). `stores/radioMetadata.ts` (55 %) and
`services/streamQuality.ts` (54 %) are the same. Part of it is exactly what
CLAUDE.md wants written down at length - browser quirks, measured numbers,
things that look wrong but are deliberate. Part of it retells how a bug was
found, which belongs in `docs/investigations/` (most of these cases already
have an entry there, so the code comment can shrink to one sentence and the
link).

What to do: go through comment by comment. Keep the quirk and the number,
move or drop the story, and where a comment explains what a block does,
first see whether a named helper or constant says it instead. No behaviour
change, so no tests; the diff should be comments only.
