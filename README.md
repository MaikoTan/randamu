# Randamu

A single-binary, idempotent image fetcher. It periodically downloads images
from pixiv (bookmarks, tag searches, the recommendation feed) and from the
unauthenticated lolicon / konachan / danbooru sources into a local directory,
so a wallpaper tool can simply pick a random file from disk.

This replaces the old Python/FastAPI random-wallpaper service.

## Features

- Sources: pixiv public/private bookmarks, tag search and the recommended
  feed; plus lolicon, konachan and danbooru (no pixiv token needed for those)
- Idempotent: files are named after the source and work id, so re-runs skip
  everything already downloaded
- WebP conversion on by default: downloads are transcoded to WebP to save
  disk space (configurable quality, can be disabled)
- Source metadata is embedded inside each image file (JPEG COM, PNG tEXt,
  WebP XMP) so files are recognisable as randamu output
- Reliable downloads: bounded concurrency, retries with backoff, `Range` resume for partial files
- Optional proxy support (`http`, `https`, `socks5`)
- Single self-contained binary (libwebp is statically linked in), low memory
- systemd timer integration through the bundled NixOS and home-manager modules
- Filters for ugoira, AI-generated works, R18/R18G, blacklisted tags and page count
- Content analysis rejects non-illustration images: QR-code posters, mosaic-censored works and fully blurred paid-site teasers
- Multi-page variations are merged into looping animated PNGs (APNG), one per variation set
- Optional wallpaper transform: portrait images are converted in place to landscape wallpapers, cropping very tall ones around the detected face and filling the sides with a blurred copy, so desktop slideshows show the whole subject instead of black bars

## Requirements

- Go 1.25+ and a C compiler with libwebp headers (or Nix). These are only
  needed to **build** randamu — the released binaries already contain libwebp
  and need nothing at runtime.
- A pixiv refresh token — **only** if you use pixiv sources; lolicon,
  konachan and danbooru need no authentication
- Optional: a proxy if pixiv is unreachable from your network
- Optional: `tesseract` for the promo-text check. The Windows x64/x86 release
  archives already include it under `tesseract/`; the Windows arm64 archive and
  the Linux/macOS archives look for it in `PATH`

## Install

- **Debian/Ubuntu** — `sudo dpkg -i randamu_*_linux_x64.deb` (or `apt install ./...`),
  installs `/usr/bin/randamu` plus `randamu.service` and `randamu.timer`; enable
  the schedule with `sudo systemctl enable --now randamu.timer`. Create the
  service user first: `sudo useradd --system --home-dir /var/lib/randamu --create-home randamu`
  (the units assume user/group `randamu`).
- **Fedora/RHEL** — `sudo rpm -i randamu_*_linux_x64.rpm`, same units and setup.
- **Arch (AUR)** — not published; build from source or use the tar.gz.
- **Windows** — run `randamu_*_windows_x64_setup.exe` (a per-architecture NSIS
  installer that also adds `randamu` to `PATH` and bundles tesseract for
  x64/x86), or use the zip with `install.ps1` to register a daily scheduled
  task. `uninstall.ps1` removes the task; the installer has its own uninstaller.
  The scripts and their options are documented in `contrib/windows/README.md`.
- **macOS** — `sudo installer -pkg randamu_*_macos_aarch64.pkg -target /`
  installs `/usr/local/bin/randamu`; the archive is unsigned, so a downloaded
  pkg may need `xattr -d com.apple.quarantine <file>.pkg` first. The tar.gz
  works without an installer.
- **Nix** — `nix profile install github:MaikoTan/randamu`, or use the bundled
  NixOS / home-manager modules (below).
- **Any other Linux** — unpack the tar.gz and schedule it yourself; reference
  systemd units live in `contrib/systemd/`.

## Getting a refresh token

Follow [this guide](https://gist.github.com/ZipFile/c9ebedb224406f4f11845ab700124362).
Never commit the token to the repository — pass it through the environment or a
systemd credential.

## Build

```bash
nix build            # ./result/bin/randamu (Linux: fully static musl binary)
# or, with libwebp dev package installed locally:
CGO_ENABLED=1 go build -trimpath -o randamu .
```

WebP encode/decode go through cgo to libwebp. Release binaries and `nix build`
use zig to compile libwebp as **static libraries** and link them into the binary
(the same cross-compile logic lives in both `flake.nix` and the release
workflow), so the binary is a single self-contained file with no system libwebp
dependency; Linux binaries are fully static and work on both glibc and musl
distributions. `CGO_ENABLED=0` also builds, but WebP conversion is skipped and
original images are kept.

## Usage

```bash
# pixiv sources need a token; only lolicon/konachan/danbooru can be omitted
export PIXIV_REFRESH_TOKEN="..."
randamu --config examples/config.json
```

A one-shot run downloads at most `limit` works per source and exits. Schedule it
with cron, a systemd timer (see below), or run it manually.

### Configuration

Configuration is JSON. CLI flags and environment variables override the file,
and the file overrides built-in defaults:

```json
{
  "images_dir": "~/.local/share/randamu/images",
  "state_dir": "~/.local/state/randamu",
  "proxy": "",
  "concurrency": 4,
  "max_retries": 3,
  "max_page_count": 10,
  "skip_ai": true,
  "skip_r18": true,
  "skip_r18g": true,
  "skip_qr": true,
  "skip_mosaic": true,
  "skip_blur": true,
  "skip_promo_text": true,
  "qr_min_coverage": 0.02,
  "merge_variations": true,
  "variation_min_similarity": 0.9,
  "variation_delay_ms": 1000,
  "variation_match_character": true,
  "max_size_mb": 0,
  "max_age_days": 0,
  "webp": true,
  "webp_quality": 85,
  "wallpaper_portrait": false,
  "wallpaper_width": 1920,
  "wallpaper_height": 1080,
  "wallpaper_portrait_aspect": 0.8,
  "blacklist_tags": ["comic", "lecture", "how-to-draw", "MMD", "3D", "3D custom girl"],
  "sources": [
    { "type": "bookmarks", "restrict": "public", "limit": 100 },
    { "type": "bookmarks", "restrict": "private", "limit": 100 },
    {
      "type": "search",
      "tag": "女の子",
      "search_target": "exact_match_for_tags",
      "sort": "popular_desc",
      "limit": 100
    },
    { "type": "recommended", "limit": 100 },
    { "type": "lolicon", "tags": ["scenery"], "rating": "safe", "limit": 20 },
    { "type": "konachan", "tags": ["scenic"], "rating": "safe", "limit": 20 },
    { "type": "danbooru", "tags": ["landscape"], "rating": "safe", "limit": 20 }
  ]
}
```

### Sources

Each entry in `sources` has a `type`:

- `bookmarks` (`restrict`: `public` / `private`), `search` (`tag`, `search_target`, `sort`, `duration`),
  `recommended` — pixiv sources; **require** a pixiv refresh token.
- `lolicon` — random works from the lolicon v2 API (`tags`, `rating`).
- `konachan`, `danbooru` — tag search / newest / random (`tags`, `rating`, `random`).

The non-pixiv sources accept extra fields:

| Field | Meaning |
|---|---|
| `tags` | tag list (konachan/danbooru join them with spaces) |
| `rating` | `safe`, `questionable` or `explicit` |
| `random` | pick a random page instead of paging forward |
| `api_base` | override the API root (mirrors); image host allowlist is then relaxed |

If any selected source is a pixiv type, a pixiv token is required; otherwise
randamu runs without one.

Config path resolution: `--config` > `$RANDAMU_CONFIG` > `$XDG_CONFIG_HOME/randamu/config.json`.

Environment variables: `PIXIV_REFRESH_TOKEN`, `RANDAMU_CONFIG`, `RANDAMU_IMAGES_DIR`,
`RANDAMU_STATE_DIR`, `RANDAMU_PROXY`, `RANDAMU_WEBP`.

### Content analysis

The `skip_qr`, `skip_mosaic`, `skip_blur` and `skip_promo_text` options (all
on by default) reject images that are not usable illustrations. The pixel
checks are pure Go; the optional promo-text check shells out to `tesseract`:

- **QR poster** — scans for QR finder patterns (the 1:1:3:1:1 corner squares)
  at a higher resolution than the other checks and rejects the image when the
  code covers at least `qr_min_coverage` (2% by default). Promo pages often
  put a small QR in a corner.
- **Mosaic censorship** — rejects the image when more than half of its
  16×16 blocks are flat and adjacent flat blocks alternate sharply, the
  checkerboard signature of pixelated censorship. A plain sky or a smooth
  gradient is not affected.
- **Full-image blur** — rejects the image when almost no pixel carries a
  sharp edge, the signature of a teaser that only exists to push viewers to
  a paid site (Fanbox, Fantia, …).
- **Promo text** — with `skip_promo_text` (on by default), OCRs the image
  with the optional `tesseract` binary and rejects pages whose overlaid text
  mentions Fanbox, Fantia, Patreon, DLsite, Gumroad, BOOTH, ci-en, Ko-fi or
  Afdian. The Windows x64 and x86 release archives bundle tesseract, so the
  check works there without installing anything. Elsewhere, when `tesseract`
  is not in `PATH` (and not bundled next to the executable) the check is
  skipped and the image is kept; add it with
  `services.randamu.extraPackages = [ pkgs.tesseract ];`.

Analysis runs once per downloaded file and never re-downloads: rejected
illust ids are remembered in `state.json` and skipped on later runs. Analysis
runs on the original download, before WebP conversion; undecodable formats are
kept unchanged.

### Variation merging

With `merge_variations` enabled (the default), the pages of one work are
grouped into variation sets and each set is merged into a looping APNG
(`variation_delay_ms` apart, 1000 ms by default), removing the pages it
merged. Consecutive pages form a set while:

- every page decoded successfully,
- the pages share the same pixel size, and
- each page resembles the first page of its set: either the overall luma
  correlation is at least `variation_min_similarity` (0.9 by default, range
  0–1), or the central half correlates at least 0.97, which covers variations
  that repaint the background or change the framing while the subject stays in
  place.

With `variation_match_character` enabled (the default), a page is also
accepted when the main character keeps the same clothing and hair colors in
the same place. It compares the saturated colors of the central subject and
their spatial distribution, so it still works when the face is hidden;
black-and-white pages have too little color for this check.

When every page belongs to one set the APNG is `{id}.png`. When a work mixes
several sets with unrelated pages — an artist uploading separate commissions
in one post — each set becomes `{id}_v1.png`, `{id}_v2.png`, … and the pages
that resemble nothing keep their page files untouched. Works that contain no
variation at all, such as ordinary multi-page manga, are left alone.

The thresholds are normalized cross-correlations, so variations that recolor
or restyle parts of the picture still merge, while sequential manga pages do
not.

A merged APNG is detected on later runs and skipped, so its pages are never
downloaded again. APNG stores every frame at full resolution, so the merged
file is roughly the size of all its pages together. WebP pages cannot be
decoded by the Go standard library and are never merged.

### Wallpaper transform

With `wallpaper_portrait` enabled, a newly downloaded portrait image is
converted **in place** to a landscape wallpaper of `wallpaper_width` x
`wallpaper_height` (1920x1080 by default):

- images whose width is at least `wallpaper_portrait_aspect` (0.8 by default)
  times their height keep the whole picture, scaled to fit the target height,
  with the sides filled by a blurred, darkened copy of the image;
- taller images are first cropped to a 4:3 band positioned on the detected
  face (the detector is a bundled anime LBP cascade, so no runtime
  dependency), falling back to a crop from the top when no face is found;
- landscape images, GIF/APNG animations and already-landscape files are left
  untouched. The source format and the embedded metadata are preserved.

The transform is best-effort: a failure keeps the original file. It is
disabled while variation merging is active, because merging needs the original
page dimensions.

### Retention

Downloads are otherwise never deleted, so the image directory grows with every
run. Two optional limits prune it after each run (both off by default):

- `max_size_mb` — when the downloaded files exceed this many MiB, the oldest
  files are deleted first until the directory fits.
- `max_age_days` — downloaded files older than this many days are deleted.

Only files randamu created are considered, recognised by their names
(`{id}_p{n}.{ext}`, `{source}_{id}_p{n}.{ext}`, merged `{id}.png` /
`{id}_v{n}.png`); anything else in the directory is left alone. Orphan `.part`
files left by an interrupted download that are older than 24 hours are removed
whenever either limit is set.

Files that belong to a work still seen in a source may be downloaded again on
a later run once retention removed them.

### WebP conversion

With `webp` enabled (the default), every downloaded JPEG or PNG is transcoded
to WebP at `webp_quality` (default 85) before it is stored, and the file
extension becomes `.webp`. This keeps the image directory small. GIF files
(possibly animated) and files that are already WebP are stored unchanged. If a
transcode fails the original file is kept and the run continues.

Because WebP output cannot be decoded by the Go standard library, variation
merging is skipped when `webp` is on, and content analysis runs on the original
download before conversion. Disable WebP (`webp: false` or `--webp off`) if you
need APNG variation merging.

### Image management

`randamu manage` reads the metadata embedded in downloaded images without
touching the network or the download state. It works with JPEG, PNG and WebP;
images without randamu metadata, GIFs, `.part` files and subdirectories are
ignored. Results are printed as JSON Lines (one image per line), sorted by
download time, newest first:

```bash
randamu manage list --images-dir /path/to/images --limit 20
randamu manage search --images-dir /path/to/images --tag "銀狼" --author HASOM
randamu manage search --images-dir /path/to/images --keyword honkai
```

Both subcommands accept `--config`, `--images-dir`, `--source` (substring),
`--id`, `--tag` (exact, case-insensitive), `--author`, `--title`, `--keyword`
(all text fields) and `--limit`. `--images-dir` overrides the configured
`images_dir`; when omitted, the config path is resolved as usual.

`--sort downloaded|id|name|title` selects the ordering (default: newest
download first; other fields ascending), `--desc` reverses it, `--format
table` prints a compact human-readable table instead of JSON Lines, and
`--count` prints only the number of matches.

Two more read-only commands summarise the same library:

```bash
randamu manage stats --images-dir /path/to/images --top-tags 20
randamu manage duplicates --images-dir /path/to/images
```

`stats` prints one JSON object with the image count, breakdowns by source and
author, the most common tags, the oldest/newest download times and any
byte-identical duplicate groups. `--top-tags 0` includes all tags.
`duplicates` prints just those groups as a JSON array (empty when there are
none); each group lists its SHA-256, size and file paths. Neither command
modifies any files.

### Exporting the library

`manage export` writes the scanned images as a manifest. It accepts the same
filters and sorting flags as `list`/`search`, so `search` can be used to preview
a subset and `export` can save exactly that subset.

```bash
# CSV to stdout (default); -o writes a file instead.
randamu manage export --images-dir /path/to/images -o library.csv
randamu manage export --images-dir /path/to/images --source pixiv --sort id -o pixiv.csv

# JSON Lines or a single JSON array.
randamu manage export --images-dir /path/to/images --format jsonl -o library.jsonl
randamu manage export --images-dir /path/to/images --format json -o library.json
```

CSV columns are `name,source,id,page,title,author,tags,url,downloaded_at`;
tags are joined with `;`. Add `--bom` when opening the CSV in Excel on Windows.
The command only reads images and writes the requested output file.

### Repairing legacy metadata

Older downloads predate embedded metadata. `manage repair` fills in what can be
recovered from the file name — source (`pixiv`), work ID, page index and the
file's modification time as an approximate download time. Titles, authors,
tags and original URLs are **not** invented; files that already have valid
metadata are left untouched. It works on JPEG, PNG and WebP in `images_dir`
only, never in subdirectories.

```bash
# Preview the plan (no files are changed).
randamu manage repair --images-dir /path/to/images

# Write the metadata for every planned file.
randamu manage repair --images-dir /path/to/images --apply
```

Like `delete`, this is dry-run by default. `--json` prints the full report;
`--show-plan N` controls how many planned files the text summary lists (`0`
for all). A file with a corrupt metadata payload is reported as unrecognized
and never overwritten. Each file's modification time is preserved when the
metadata is written, so repeated runs are idempotent.

### Deleting images

`manage delete` removes images from the library. It only ever touches files
with valid randamu metadata directly inside `images_dir` — the same set that
`manage list` sees. **It is a dry-run by default**: add `--apply` to actually
remove files.

```bash
# Preview deletions, then apply them.
randamu manage delete --images-dir /path/to/images --source danbooru --tag "commentary"
randamu manage delete --images-dir /path/to/images --source danbooru --tag "commentary" --apply

# Remove byte-identical duplicates, keeping the oldest file of each group.
randamu manage delete --images-dir /path/to/images --duplicates
randamu manage delete --images-dir /path/to/images --duplicates --apply
```

Without `--duplicates`, at least one filter (`--source`, `--id`, `--tag`,
`--author`, `--title`, `--keyword`) is required, so a bare
`manage delete --apply` cannot wipe the directory. Duplicate mode compares
file contents by SHA-256 and keeps the copy with the oldest modification
time (ties broken by file name). Paths outside `images_dir`, directories and
symlinks are always refused.

### Verifying the library

`manage verify` is a read-only integrity check of `images_dir`. It decodes
every image to catch corrupted files, detects images without randamu
metadata, orphaned `.part` files older than 24 hours, and byte-identical
duplicates, and prints a summary:

```bash
randamu manage verify --images-dir /path/to/images
randamu manage verify --images-dir /path/to/images --json
```

`--json` prints the full machine-readable report. Because verify decodes
every file, it takes noticeably longer than `list` or `stats` on a large
library. GIFs (animated, no metadata by design) and non-image files are
expected and not reported.

### Embedded source metadata

Every stored file carries a compact `randamu:v1:{json}` payload identifying its
source, work id, page, title, author, tags, original URL and download time. It
is written into the image container without touching pixel data:

- **JPEG** — a `COM` segment,
- **PNG** — a `tEXt` chunk with keyword `Randamu`,
- **WebP** — an XMP chunk (fourcc `XMP` + trailing space).

The metadata both marks a file as randamu output and lets a future management
tool recover where each image came from.

### Token sources

Only pixiv sources need a token. Tried in order:

Tried in order:

1. `--refresh-token-file <path>`
2. `PIXIV_REFRESH_TOKEN`
3. `<state_dir>/refresh_token` (rotated token from a previous run)
4. `$CREDENTIALS_DIRECTORY/pixiv_refresh_token` (systemd `LoadCredential`)

If pixiv rotates the refresh token, the new value is written atomically to the
state directory with mode `0600`.

### CLI

```
--config PATH               config file
--images-dir PATH           override download directory
--state-dir PATH            override state directory
--proxy URL                 proxy for API and image requests
--concurrency N             parallel downloads
--refresh-token-file PATH   file containing the refresh token
--source TYPE               only run this source type (repeatable)
--webp on|off               convert downloads to WebP (default on)
--webp-quality N            WebP quality 1-100 (default 85)
--dry-run                   list what would be downloaded or deleted, write nothing
--log-level LEVEL           debug|info|warn|error
--version
```

Exit codes: `0` success (including skips), `1` fatal, `2` invalid config,
`3` authentication failure (pixiv sources only), `4` one or more downloads
failed after retries.

## Idempotency

- pixiv files are named `{illust_id}_p{n}.{ext}`; other sources prefix the
  source name (`{source}_{id}_p{n}.{ext}`) so numeric ids from different
  sources do not collide. Existing files are skipped with a single `stat`.
  Files downloaded by the old fish/aria2c script are recognized.
- When WebP conversion is on, an existing `.webp` file also counts as present,
  so a work is not downloaded twice under different extensions.
- Downloads are written to `<name>.part` and atomically renamed on success.
  Interrupted transfers resume with an HTTP `Range` request on the next run.
- Per-source cursors live in `<state_dir>/state.json`; a page's cursor only
  advances after every job from that page completed or was permanently skipped.
- State loss is safe: downloads are deduplicated by filename.

### State directory

| File | Purpose |
|---|---|
| `state.json` | pagination cursors, recommended offset, recently viewed ids, rejected illust ids |
| `refresh_token` | rotated refresh token (mode `0600`) |
| `lock` | prevents overlapping runs |

## NixOS module

```nix
{
  inputs.randamu.url = "github:MaikoTan/randamu";

  # in a NixOS configuration:
  imports = [ inputs.randamu.nixosModules.default ];

  sops.secrets."pixiv/refresh_token" = { };

  services.randamu = {
    enable = true;
    refreshTokenFile = config.sops.secrets."pixiv/refresh_token".path;
    settings = {
      sources = [
        { type = "bookmarks"; restrict = "public"; limit = 100; }
        { type = "recommended"; limit = 100; }
      ];
    };
  };
}
```

Defaults: user/group `randamu`, images in `/var/lib/randamu/images`, state in
`/var/lib/randamu`, timer runs `daily` with a randomized delay of one hour.

## home-manager module

```nix
{
  imports = [ inputs.randamu.homeManagerModules.default ];

  sops.secrets."pixiv/refresh_token" = { };

  services.randamu = {
    enable = true;
    refreshTokenFile = config.sops.secrets."pixiv/refresh_token".path;
    settings.sources = [
      { type = "bookmarks"; restrict = "public"; limit = 100; }
      { type = "recommended"; limit = 100; }
    ];
  };
}
```

Defaults: images in `$XDG_DATA_HOME/randamu/images`, state in
`$XDG_STATE_HOME/randamu`, user-level systemd timer running `daily`.

Common module options: `imagesDir`, `stateDir`, `configFile`, `settings`,
`refreshTokenFile`, `environmentFile`, `proxy`, `onCalendar`,
`randomizedDelaySec`, `extraArgs`.

## Development

```bash
nix develop
go vet ./...
go test -race ./...
```

## Security

- The refresh token is read from the environment or a systemd credential, never
  from the JSON config.
- Image downloads are restricted to an allowlist of known image hosts (pixiv
  `i.pximg.net`, konachan and danbooru CDNs); a source with a custom `api_base`
  relaxes this to any `https` host. Pagination cursors are restricted to the
  pixiv API host.
- Downloaded files are validated by `Content-Type` and magic bytes.

## License

[MIT](LICENSE). The Windows x64/x86 release archives bundle Tesseract OCR;
see [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md) for its components and
licenses.
