# Lifecycle

How media downloads run and how profile media and avatars are selected.

1. A source adapter discovers a remote image, and its snapshot write
   registers it inside the same transaction (`replaceMediaLink` in
   `internal/store/sqlite/source_write.go`).
2. The candidate is deduplicated by normalized source URL, recorded as
   `pending`, and linked to its owner. Registration does not download bytes.
3. The media step works through the queue in [batches](#step-bounds) of 20
   assets until it is empty. Never-checked assets come first, ordered by their
   newest owner (a video's scheduled or published time, or the publication
   time of the post or schedule post that links it), so thumbnails the board
   shows first are not left pending by a same-synchronization tie. Already
   checked assets and assets without a dated owner follow by creation or
   last-check time. It downloads within the
   [download bounds](#download-boundary), writes the bytes through a root
   confined to `data/` into
   `<source>/sha256/<first-two>/<content-sha256>.<extension>`, reuses an
   existing file there only when its hash agrees and otherwise atomically
   replaces it with the verified bytes, since the content address is
   authoritative, and records the row as
   `ready` with the width and height its header declares
   (`SaveMediaDownload` in `internal/store/sqlite/media_commands.go`). The same
   step measures up to 50 ready files cached before dimensions were probed,
   reading each contained, hash-checked file's header only, and reports them
   as `measured`; a run that measures any advances the dashboard revision. It
   then makes the [resized copies](resized-copies.md#making-copies) of up to 100 ready images
   that have none yet, newest first, and reports them as `resized`.
4. A failed or unavailable request updates the row to `failed` or `missing`.
   Existing ready files are retained; a failed synchronization never clears a
   known snapshot. Downloaded bytes that cannot be published, such as a
   content address the step cannot write, record `media_write_failed`.
   Transient failures (`media_timeout`, `media_unavailable`,
   `media_body_unavailable`, `media_rate_limited` and `media_write_failed`)
   back off from 30 minutes,
   doubling to a maximum of 24 hours. Missing files and other HTTP errors are
   retried after 24 hours. Rejected destinations, invalid images and oversized
   bodies are not retried automatically. Rediscovering the same URL preserves
   its retry deadline, including for ready files whose revalidation failed.
   A successful download or 304 revalidation clears the failure state.
5. A YouTube thumbnail stored at `hqdefault` or `sddefault` (including
   their `_live` forms) is first requested at each larger size, largest
   first. Any YouTube size that answers 404 is followed by the next smaller
   one, ending with `hqdefault.jpg`, and a niconico `.L` thumbnail that
   answers 404 is requested at its plain size. The first file served wins. A
   larger size that fails for good (a rejected redirect, an invalid image, an
   oversized body) is passed over too; any other failure ends the attempt, so
   a revalidation never replaces a large file with a smaller one because of a
   transient error. The stored `ETag` and `Last-Modified` go only to the size
   the cached file came from, told by its width (1280, 640 or 480 pixels);
   while the width is unknown they go to the asset's own URL and its smaller
   sizes, never to a larger one. The bytes are stored under the original URL,
   so the asset identity and links do not change.
6. A ready YouTube thumbnail linked to an upcoming video, or to one that
   started or was published within the last 24 hours, is revalidated at most
   every 30 minutes with its stored `ETag` and `Last-Modified`. So is the
   thumbnail of any video whose watch page was read after the file was last
   checked (a [follow-up check or refresh request](../sources/youtube-videos.md#follow-up-checks-and-refresh-requests)),
   whatever its age. A revalidation that fails with a code that is not
   retried (an invalid image, an oversized body, a rejected redirect) keeps
   the file; the 30-minute timer then leaves it, and the next watch-page read
   of its video checks it again. A ready, linked YouTube thumbnail at a fixed
   size whose cached file is narrower than 1280 pixels (the `maxresdefault`
   width) is revalidated so a larger size replaces it once YouTube has one:
   30 days after its last check, or, when the file had been cached longer
   than that by then, as long again, so the checks of a video YouTube never
   made a larger size for grow rarer. A 304 only records the check; new bytes become the next
   content-addressed version, and only a changed hash advances the dashboard
   revision.
7. The file a revalidation replaces stays in the cache. `media_versions`
   keeps its hash, path, MIME type, size and fetch time under the asset ID,
   and every video linked to the asset records the replaced thumbnail in
   `video_revisions`. An operator can pin such a version, or the file of an
   earlier thumbnail URL, from the video's history.

## Step Bounds

One media step attempts at most 500 files and starts no new file after five
minutes. It then makes copies for at most 100 images and starts none after
two more minutes, which leaves the rest of the run's 20 minutes to the
steps after it. Images the bound leaves are made by the next step.
Each asset is attempted at most once per step, so an asset that stays due
after its check cannot repeat; a batch that holds no asset new to the step
ends it. A file that fails, including one whose bytes cannot be published,
does not end the step; a store that cannot record the failure, such as after
a lost lease, does. A `media_rate_limited` answer ends the step at once. The bounds are
constants (`StepBounds` in `internal/mediadownload`).

The step result records `attempted`, `ready`, `unchanged`, `missing` (files
the source answered 404 for), `failed`, `measured`, `resized` and
`remaining`: the never-checked assets still queued when the step ends. When
a bound ends the step, `stopped` names it (`media_file_cap`,
`media_time_budget`, `media_rate_limited` or `media_no_progress`). The step
is `partial` while `remaining` is above zero or any file failed or was
missing, and the next synchronization continues with the queue, so a history
window's images arrive over a few runs.

## Download Boundary

`internal/mediadownload` accepts only HTTPS URLs on port 443 on X's
`*.twimg.com` media CDN subdomains, YouTube's `*.ytimg.com` thumbnail CDN
subdomains, Bilibili's `*.hdslb.com` cover CDN subdomains (`i0`, `i1`, `i2`
and so on) and niconico's one thumbnail host, `nicovideo.cdn.nimg.jp`. The
suffix check requires a real subdomain boundary, so
lookalike hosts and the bare parent domains are rejected, as are userinfo,
fragments and query keys that look like credentials (`token`, `secret`,
`auth`, `api_key` and the like). Redirects are followed by hand: at most three,
each revalidated against the same policy. One ten-second deadline covers the
redirects, headers and body of a request (a smaller YouTube thumbnail size
gets its own). Bodies are capped at the operator's largest image setting
(10 MiB by default, at most 50 MiB; see
[Sync settings](../../operations/configuration/sync.md#sync-settings)), and the
sniffed magic bytes must
be a supported image whose type agrees with a declared image `Content-Type`.
Failures become fixed codes (`media_destination_rejected`,
`media_redirect_rejected`, `media_timeout`, `media_missing`,
`media_response_oversized`, `media_invalid_image` and so on); no upstream body
is stored.

The host policy is kept in code because this is also an SSRF boundary; the
broader privacy allowlist is not a download permission list. This queue
claims only `x`, `youtube`, `bilibili` and `niconico` assets and accepts
images only; an X video's MP4 file (an `x-video` asset) is the
[video pass](#video-files)'s. A failed redownload
keeps the ready file, and versioned public reads never fetch media. Cached
files, including versions a revalidation replaced, are kept deliberately;
there is no garbage collection.

Content-addressed paths are deliberately preferred over layouts such as
`pics/x/<timestamp>` or `pics/youtube/<video-id>`. Ownership already lives in
`media_links`; storing bytes by hash deduplicates identical files, makes path
validation deterministic, and allows atomic replacement without trusting a
platform identifier as a path component.

## Video Files

After the images and their copies, the media step downloads the MP4 files
of X videos and GIFs (`x-video` assets, see
[Database Model](layout-and-model.md#database-model)) linked to a live post or
to a reposted `x_statuses` row: never-checked files first, newest owner first,
then failures whose retry is due, with the image queue's backoff and codes. At most 20 files
per step, none started after three minutes; a file may run two minutes
past that, so the pass ends within five. A `media_rate_limited` answer ends
the pass. Its counts are the step result's `videos`
(`attempted`, `ready`, `missing`, `failed`, `remaining`, `stopped`), and
they make the step `partial` like the images'.

Only HTTPS on port 443 of `video.twimg.com` is requested, with at most
three redirects that each stay on that host. A request is let go when its
headers or its next body bytes take longer than 30 seconds, or the whole
file longer than ten minutes. The body streams to a temporary file under
`data/x/sha256/`, hashed as it is written, and must open with an MP4 file's
`ftyp` box under a declared `video/mp4` or `application/octet-stream` type
(`media_invalid_video` otherwise, not retried). A body over the operator's
largest video setting (200 MiB by default, at most 1024 MiB, `0` downloads
none; see [Sync settings](../../operations/configuration/sync.md#sync-settings))
fails as `media_response_oversized`. A complete file moves to
`x/sha256/<first-two>/<sha256>.mp4`, the asset becomes ready and the
dashboard revision advances. A file is never revalidated: X does not
change the bytes behind a video's address.

`/media/<id>` serves a ready video as `video/mp4` within the 1024 MiB
bound, with ranges, so a browser can seek; resized copies are made of
images only.

## Selected Profile Media

Profile discovery reads at most 4 MiB of page bytes. Candidate downloads read
at most 15 MiB of image bytes, verify MIME and magic bytes, and follow at most
three independently allowlisted redirects under one deadline covering headers
and the complete body. Timeout/oversize failures cancel the response.

A candidate download and an explicit selection are separate operations. A failed
redownload records its outcome/error while keeping any ready candidate and
selected file available. A successful redownload updates the candidate hash and
MIME only; the selected file keeps its own active hash/MIME and versioned public
URL until the operator selects it. `/media/profile/:slot` validates and serves
that selected version, so its bytes, ETag, and URL hash agree. Selecting writes
`data/avatar/<slot>.<ext>` for the chosen slot. Deleting a candidate removes
only its row: its content-addressed file and any selected file stay on disk.

Startup repairs selected hash/MIME from the selected file's bytes rather than
the candidate, whatever the stored active metadata says. This is
idempotent and retains the manual selection and candidate version. Reads require
both the stored path and its symlink-resolved target to stay inside `data/avatar/`,
a regular file under the 15 MiB profile limit, and the existing supported-image
magic-byte validation. Unavailable/illegal files clear only active hash/MIME,
leaving other snapshots and configuration intact. HTTP uses the same bounded
reader, checks its hash/MIME against active metadata, and sends those exact bytes;
an unexpected file replacement returns 404 until reconciled or selected again.

reads and writes stay bounded under the same path, MIME, magic-byte, and
redirect limits as [Selected Profile Media](#selected-profile-media).

## Account Avatars

Per-account X avatar downloads queue into `media_assets` with `source = 'x'`
and no `media_links` rows, so the `media` sync step fetches remote `pbs.twimg.com`
images under `data/x/sha256/`. Manual uploads store content-addressed images
under `data/avatar/sha256/`. `GET /media/account-avatar/{id}?v={sha256}` (and
`HEAD`) serves a ready candidate by validated 64-hex candidate ID and matching
SHA-256 hash using the same root-contained streaming checks and immutable cache
headers as `/media/{id}`.

Workflow and operator downloads synchronize every candidate linked to the same
`media_id` in one transaction, including ready candidates whose bytes change.
An unchanged manual or hidden selection stays selected or hidden. Automatic
selection follows the [candidate observation order](../data-model.md)
rather than download completion. A changed media version or visible avatar
advances `dashboard_revision`; replaced shared media files retain their version
metadata. Reporting a cached URL reconciles its candidate with the stored asset.
