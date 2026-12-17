# ADR 0006: Skin cursors set on the X11 window

- Status: Accepted
- Date: 2026-12-17
- Deciders: project owner
- Related: ADR 0005, plan Phase 6D

## Context

Classic skins may ship up to about 30 `.cur` files, one per area of the main
window, equalizer, and playlist. Ebitengine only offers the stock cursor shapes:
it has no call that takes an image, and it does not expose the window handle.

`internal/winshape` already finds the window by `_NET_WM_PID` over its own X
connection, and X11 lets any client set the cursor of any window.

## Decision

- **`internal/skin` decodes the files** into frames with an image, a hotspot,
  and a delay. Animated ones are ANI data (RIFF) under the same `.cur` names.
  `x/image/bmp` cannot read them, as they have no file header and end in a 1-bit
  mask. A missing or damaged cursor falls back to the plain cursor of its window,
  then to the system cursor, and never rejects the skin.
- **`internal/ui` picks the area** in `Update()` from the pointer's hit test and
  reports changes only. A held button keeps its cursor until release.
- **`internal/winshape` sets the cursor** through the RENDER extension, which
  keeps colors and alpha, and hands it all frames of an animation
  (`CreateAnimCursor`). It connects only once a skin with cursors is used, and
  works with and without `-borderless`.
- **Ebitengine's cursor stays untouched.** `SetCursorShape` and `SetCursorMode`
  would replace ours, so designlint rejects them.

## Consequences

- The X server moves and animates the pointer: no redraws, no lag, and no clipping at the
  window edge or a `region.txt` outline.
- On Wayland this relies on XWayland, which Ebitengine needs anyway. A native
  Wayland backend would need cursor images from Ebitengine itself.
- Other platforms keep the system cursor.
- Cursors stay at their own size when the window is scaled.
- Pixels that invert the screen on Windows keep their own color instead, as an
  alpha image cannot invert.
- Files named `.ani` are ignored, as classic skins only use the `.cur` names.

## Alternatives considered

- **Drawing the cursor in `Draw()`.** Every mouse move would defeat the skipping
  of unchanged frames, the cursor would trail the pointer, and the window would
  clip it.
- **Ebitengine's stock shapes.** They cannot show the skin's artwork.
- **Core protocol cursors.** Limited to two colors without alpha.
