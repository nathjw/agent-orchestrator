# Brand assets

`ruto.svg` and `AO.icon` are the source artwork for the retained desktop icons and mascot. `scripts/generate-brand-assets.swift` regenerates the artwork, Icon Composer layers, desktop icon catalog and raster formats. It requires macOS with Xcode/Icon Composer tools; it is not a Linux build step.

The thin package uses `frontend/assets/icon.*` and, on macOS, `Assets.car`. Keep generated outputs with their sources when changing the brand. The generator no longer builds mobile, tray, QR, or documentation assets.
