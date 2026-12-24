# Packaging etherpad-go

The server binary contains the browser part of Etherpad (`//go:embed assets`).
Building that part needs Node.js, pnpm and the npm registry. If your build
environment has no network, use the built files of the release instead; then
Go is all you need.

## What to download

From a release `<version>` (for example `0.8.0`, tag `v0.8.0`):

| File | Content |
| --- | --- |
| `https://github.com/ether/etherpad-go/archive/refs/tags/v<version>.tar.gz` | The source |
| `https://github.com/ether/etherpad-go/releases/download/v<version>/etherpad-go-<version>-assets.tar.gz` | The built browser files |
| `https://github.com/ether/etherpad-go/releases/download/v<version>/checksums.txt` | SHA-256 of the release files, the assets archive among them |

Releases up to 0.7.0 have no assets archive.

## Layout of the assets archive

The paths are relative to the root of the source tree. The archive has no
directory of its own around them, and contains only files that are not in the
source:

```
assets/css/build/            stylesheets of the pad
assets/js/admin/             the admin page: index.html and its assets/
assets/js/pad/assets/        pad.js
assets/js/sheet/assets/      sheet.js
assets/js/slides/assets/     slides.js
assets/js/timeslider/assets/ timeslider.js
assets/js/welcome/assets/    welcome.js
```

The names of the files in `assets/js/admin/assets/` change from release to
release.

## Building

```bash
tar -xzf v<version>.tar.gz
tar -xzf etherpad-go-<version>-assets.tar.gz -C etherpad-go-<version>
cd etherpad-go-<version>
CGO_ENABLED=0 go build -ldflags="-s -w" -o etherpad-go .
```

The Go modules have to be there already: in the module cache, or in `vendor/`
(`go mod vendor`). The generated Go code of the templates (`*_templ.go`) is
part of the source, so `templ` is not needed. Do not run
`etherpad-go prepare`, which builds the browser part with pnpm.

The files have to be in place before `go build`: without them the server
compiles as well, but the pads and `/admin/` come without scripts and styles.
