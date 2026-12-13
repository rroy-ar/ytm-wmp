# ADR 0004: Gapless playback by splicing sources under one player

- Status: Accepted, amended 2026-12-13 (crossfade)
- Date: 2026-12-13
- Deciders: project owner
- Related: ADR 0001, ADR 0003, plan Phase 6E

## Context

Every track ran through its own pipeline: ffmpeg reached EOF, the player was
torn down, the queue advanced, and a new ffmpeg and player started. Three
separate defects made transitions audible:

1. **Startup gap**: opening the next stream takes ~150-250 ms even with its URL
   already cached.
2. **Clipped endings**: the sink stopped the player at ffmpeg EOF, discarding
   what Ebitengine had buffered (0.5 s by default, up to 5 s with the Settings
   buffer).
3. **Clipped beginnings**: `-fflags +nobuffer` makes ffmpeg discard the packets
   it reads while probing, which is the first 20 ms (960 frames) of an Opus
   stream. It brought no measurable startup benefit.

## Decision

- **Splice below the player.** `audio.Chain` is a `Source` that continues with
  an armed next source at EOF, inside the same stream of reads. The player, EQ
  filter state, and visualizer tap keep running, and `playback.Sink` is
  unchanged. Partial frames are zero-padded so channels cannot swap.
- **Preload 15 s before the end.** The actor opens the next track's ffmpeg and
  reads one second ahead (`audio.Preroll`), which hides startup latency and
  detects stale URLs while there is time to retry. The window has to exceed the
  largest player buffer, because the player reads that far ahead.
- **Switch tracks when the splice is heard, not when it is read.** The chain
  reports the splice as a stream position; the actor polls the sink position
  (every 10 ms, only while a splice is pending) and then advances the queue. The
  sink position keeps counting, so the actor sets `baseOffset = -spliceAt`,
  which is published atomically with the new track in the `Snapshot`.
- **Drain on natural EOF.** `EbitenSink.Play` returns once the buffered samples
  have played.
- **Drop `+nobuffer`.**
- **Queue edits.** Any change to the queue, shuffle, repeat, or autoplay drops
  an armed source and preloads again. If the player has already read into it,
  the actor re-checks the queue at the splice and falls back to a regular track
  change when the successor is no longer the same.

## Consequences

- State stays `Playing` across a gapless advance: observers see `TrackChanged`
  and a new `Snapshot`, not `Ended`/`Resolving`. A track that follows itself
  (repeat one) bumps `SeekSeq` so MPRIS clients learn that the position reset.
- Two ffmpeg processes and connections exist for the last seconds of a track.
- Transitions still have a gap when the duration is unknown or wrong by more
  than the window, when the preload fails, or when the queue is edited in the
  last moments. These use the regular start, including its error reporting.
- If ffmpeg fails during the last seconds of a track whose successor is armed,
  playback continues with the successor and logs a warning instead of stopping
  in `StateError`.
- Silence that is part of the recordings is kept unless a crossfade is set.

## Amendment: crossfade and settings

With real tracks the exact join still sounded like a gap: six tracks from one
queue ended in 1 to 6 s of silence that is part of the recording.

- `playback.Transitions{Gapless, Crossfade}` is owned by the actor, changed with
  `SetTransitions`, published in the `Snapshot`, and saved as `gapless` and
  `crossfade_sec` (0-12). Changing it re-arms the current track's successor.
- The crossfade is measured from the end of the *music*, the last frame above
  about -50 dBFS, and drops the silence after it. That point is only known once
  the track has been read to its end, so `audio.Chain` reads the rest of the
  track ahead on its own goroutine (at most 60 s of PCM, 23 MB) and the preload
  window grows by the fade plus 10 s.
- The overlap uses an equal-power curve. It is limited to half of either track,
  and gets shorter when the successor is ready late.
- The UI switches tracks when the overlap starts.
- The default is 0, the sample-exact join, because a crossfade would damage
  albums whose tracks flow into each other.

## Alternatives considered

- **A second player started at the right moment.** Rejected: start times are only
  as precise as the audio callback, and EQ/visualizer state would be split.
- **ffmpeg's concat demuxer.** Rejected: the queue would have to be fixed when
  the process starts, and stale URLs could not be retried per track.
- **Switching tracks when the next source is first read.** Rejected: title and
  clock would be ahead of the audio by the player buffer, up to 5 s.
