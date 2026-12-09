# NowPlayingView.vue: visualizer and Milkdrop control as their own piece

**Status:** open, refactoring only. Found 2026-12-09 in the same sweep as
[PlaylistBuilderDialog](playlist-builder-dialog-split.md).

## What is there

`src/renderer/src/views/NowPlayingView.vue` is about 1060 lines of script
behind a 4-line template: it is the adapter that feeds
`components/now-playing/` (which the party guest page renders too, through
`party/guestSource.ts` - see CLAUDE.md, "Now Playing is shared with party
guests"). Most computed props are one-line mappings from stores, which is
what an adapter is.

What does not belong to the adaptation is the visualizer and Milkdrop
control, about 30 members: `visualizerAvailable/Active/Mode/Smoothing/Color`,
`milkdropAvailable/Active/Mode/BeatSongId/CoverArtId/TimerSeconds`,
`castFeed`, the watchers `showVisualizer`/`milkdropEnabled`, and the methods
`startVisualizerEvents`, `stopVisualizerEvents`, `visualizerSample`,
`sampleFrequencies`, `milkdropWaveform`, `milkdropBeat`,
`pickMilkdropPreset`, `nextMilkdropPreset`, `milkdropTooHeavy`,
`milkdropPresetUsable`, `toggleVisualizer`, `toggleMilkdrop`. It decides
local versus cast feed, runs the visualizer event stream, and rotates the
preset pool.

## Suggested cut

- The decisions (which mode, which feed, whether Milkdrop is usable here,
  which preset comes next) as plain functions in
  `services/milkdrop/` or `services/visualizer/`, unit-tested.
- The event stream lifetime (start/stop on mode changes) stays in the view
  or moves to a small mixin; it is component lifetime, not logic.
- `party/guestSource.ts` has its own copy of part of these decisions
  (`visualizerAvailable && !isCompact() && !prefersReducedMotion()`);
  check whether both can use the same functions afterwards.

Behaviour must stay identical in the app and on the guest page; the layout
browser tests (`NowPlayingView*.layout.browser.test.ts`) cover the
rendering side.
