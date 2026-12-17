# ADR 0005: Borderless window shaped with the X11 SHAPE extension

- Status: Accepted
- Date: 2026-12-16
- Deciders: project owner
- Related: ADR 0002, plan Phase 6C

## Context

Classic skins may ship a `region.txt` whose polygons outline the visible part of
the main window and equalizer. Winamp passed them to `SetWindowRgn`, so the
cut-away pixels were neither drawn nor clickable. Ebitengine has no equivalent:
it offers a transparent framebuffer, which needs a compositor and still receives
the clicks, and an all-or-nothing `SetWindowMousePassthrough`.

A shaped outline also makes no sense under an OS title bar, which the window had
until now.

## Decision

- **The window is borderless by default** and is dragged by the skin's title
  bars through `ebiten.SetWindowPosition`. The drag works from the screen cursor
  and window positions at the press, so a window manager's frame offset or a late
  move cannot accumulate. `-borderless=false` restores the OS title bar and turns
  region masks off.
- **`internal/skin` rasterizes the polygons** into one 1x mask per window
  (nonzero winding, union of polygons). Bad sections warn and stay rectangular.
- **`internal/ui` stacks the masks** like the rack. It erases the cut-away pixels
  last in `Draw()` and hides the pointer from the widgets there. Popups drawn
  over the rack (toasts, the context menu) are added to the mask while open, so
  the outline never cuts them.
- **`internal/winshape` applies the mask to the OS window** with the SHAPE
  extension over its own X connection (`github.com/jezek/xgb`, pure Go). It finds
  the window by `_NET_WM_PID`, since Ebitengine does not expose the handle, and
  reapplies the shape when the window is resized. It connects only once a skin
  with a region is loaded.

## Consequences

- On X11, cut-away areas show and click through to the window behind, with or
  without a compositor.
- Elsewhere the transparent framebuffer still shows the outline, but clicks in
  cut-away areas are swallowed rather than passed on.
- The minimize button depends on the window manager; tiling ones such as i3
  ignore the request.
- The outline is binary, so edges are not antialiased at fractional scales.

## Alternatives considered

- **Transparency alone.** Shows black instead of the desktop without a
  compositor, and cannot pass clicks through.
- **Toggling `SetWindowMousePassthrough` by cursor position.** Races with fast
  clicks and stops delivering the events needed to turn it back off.
- **`_NET_WM_MOVERESIZE` for dragging.** Smooth, but X11-only, and the window
  manager consumes the button release the UI waits for.
