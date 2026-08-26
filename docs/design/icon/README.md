# The icon of telar.app

A plain weave: three threads one way, three the other, each crossing over and under the last. One
thread runs in the accent, almost whole, from edge to edge — the one that is being worked.

`spec.md` does not cover the app icon; §05 is about SF Symbols inside the app. This directory is
the authority on the icon, and it holds the sources. The build is `app/Telar/Telar.icon`.

| file | what it is |
|---|---|
| `weave.svg` | the neutral threads, at `#cfd3e5`. Segmented where a thread passes under |
| `thread.svg` | the live thread, at accent-2 `#a7a1db` |
| `preview.svg` | the two composed over the ground, under an approximate squircle. Not a build input |
| `rendered.png` | what Icon Composer actually exports, with the system's own relief |

The interlacing is what keeps three parallel lines from reading as a hamburger menu, and it is
carried by the *gaps*: a thread that passes under is drawn as two segments with the crossing thread's
width between them. Closing those gaps flattens the weave into a grid; widening them breaks the
threads into pills. 92 px of gap against a 70 px stroke is the measured middle.

It relates to `MenuBarIcon.swift` without repeating it. The menu bar has three threads and no
crossing, because at 18 × 14 an interlacing is mud — and because there the filled threads carry a
count, which an app icon must never try to say.

## The ground is not a layer

There is no `background.svg`, and adding one back is the mistake this paragraph exists to prevent.
The ground belongs in `fill` in `icon.json`, as the Nocturne base `#161826`. A 1024 × 1024 rectangle
added as a bottom *layer* looks identical in the `.icns` and is wrong: with no fill declared, the
system treats the whole stack as foreground, applies its glass treatment to all of it, and the Dock
draws the icon as a white slab with the weave as a ghost. The `.icns` never shows this — it is the
flat fallback — so check the Dock, or ask `NSWorkspace.shared.icon(forFile:)`, which is what the Dock
draws.

`translucency` is off for the same reason. The icon is flat by design; the relief is the weave.

## Rebuilding the `.icon`

Icon Composer ships inside Xcode:

```bash
open -a "Icon Composer" app/Telar/Telar.icon
```

The two layers are already sized for it — the canvas is 1024 and the art sits inside 192–832, which
leaves the corner radius room to cut without touching a thread. Export over `app/Telar/Telar.icon`;
`ASSETCATALOG_COMPILER_APPICON_NAME` already points at it.

Icon Composer also drops a 1024 PNG preview next to the export. It does not belong in `app/Telar/`,
which is a synchronized group — anything left there is copied into the app bundle.
