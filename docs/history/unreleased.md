# Unreleased

> [!IMPORTANT]
> Posts X no longer has show on the board, Past posts, the public API and MCP
> after the upgrade, except deleted replies to other accounts. To keep them
> out, turn off **Show posts deleted on X** at the top of the console's Posts
> page; posts an operator showed by hand stay shown either way.

<details>
<summary><strong>Upgrade notes</strong></summary>

- `GET /api/admin/posts/settings` and `PUT /api/admin/posts/settings`
  read and store `{showDeleted}`, the app setting `posts_show_deleted`.
- `GET /api/admin/works/settings` and `PUT /api/admin/works/settings` read
  and store `{showDeleted}`, the app setting `works_show_deleted`, and
  `GET /api/works/uploads` adds `showDeleted`. Unset, it is `true`.
- `GET /api/admin/sources` adds `x.archiveAccounts`.
- Public posts, in the dashboard, the post archive and MCP, add
  `deletedOnX: true` to a post X no longer has. The browser keeps Past posts
  under the new storage key `kano-post-archive-v2` and removes the earlier
  one.
- `/api/admin/sync-settings` adds `mediaMaxMegabytes` (1–50, default 10),
  stored as `sync_media_max_mb`; the media cache reads and serves files up
  to 50 MiB.
- Startup rebuilds `posts_account_instant_idx` without the deleted and
  unlisted terms, which the queries check on its rows, and stores
  `posts_show_deleted` as `1` with one dashboard revision step when the
  setting is absent. No post row changes.
- X API reads ask for media `variants`. Startup links the MP4 file of every
  stored X post's videos and GIFs that its `raw_json` names as a pending
  `x-video` media asset (`post-video` and `quote-video` links), once, and
  stores `x_video_links_backfilled`; the next media steps download them
  into `data/x/sha256/`, up to 20 per step.
- `/api/admin/sync-settings` adds `mediaVideoMaxMegabytes` (0–1024, default
  200), stored as `sync_media_video_max_mb`. The media step's result adds
  `videos` counts.
- Public post and quote media items add `videoUrl`, the `/media` route of a
  cached video or GIF file, served as `video/mp4`, or `null`.
- `GET /api/admin/x-statuses` accepts `reason=replied`, and each status adds
  `repliedAt` and `repliedBy`.
- `GET /api/posts` and `GET /api/posts/months` take `kind`: `post` (the
  default, the posts they listed before), `reply`, `repost` or `all`; any
  other value answers 400 `invalid_kind`. Post items add `kind`,
  `replyToStatusId`, `conversationId` and `replyTo`, and the `repost` and
  `all` kinds list repost items with `kind: "repost"`, `id`,
  `accountHandle`, `accountUrl`, `repostedAt` and `status`. No other public
  read changes.
- When the FxTwitter timeline lists a recent repost not stored with its own
  ID, which no earlier successful feed read left undated, the X step makes
  one more request per account, to
  `api.vxtwitter.com/<handle>?with_tweets=true`, and its result adds
  `repostsDated` and `repostFeedErrors`.
- `kano-go x-archive import -from <kano_official>/posts` imports the
  reference X archive and takes the place of `kano-go x-archive reposts`;
  run it with `-dry-run` first.

</details>

<details>
<summary><strong>Public pages</strong></summary>

- Posts deleted from X show on the wall and in Past posts while the console
  setting is on, so Past posts lists the archived posts of kano_hanayori and
  Kanolive_ under their accounts. Each carries a quiet **Deleted** mark in
  place of its link to X, and its videos and GIFs open in the image viewer.
- X videos and GIFs play in the image viewer once the site has saved them,
  a GIF looping without sound; until then they open the post on X.
- Past posts has **Posts**, **Replies**, **Reposts** and **All** tabs on a
  bar that stays over the timeline as it scrolls, beside the month being
  read and its post count. A reply shows the post it answers above it, or a line naming
  whom it answers, without repeating the @mention; a thread reads as one
  block; and the reposts an account made in a row on one day gather into
  compact rows, dated by the repost, the first two shown. Every tab keeps
  the same account cards, an account with nothing in the tab showing 0
  and unavailable, and bilibili's card follows Kano's two current accounts.
- On phones and tablets Past posts has one slim bar in place of the tabs and
  the account cards: the account portraits, which open a menu of the account
  cards, the month and day in view in the middle, and a menu of the post
  types. **Latest** floats at the bottom only away from the newest month,
  and on phones each day's date is a small label on its line.
- Past posts lists Kano's reposts of statuses an earlier import had stored
  as other authors' posts, and a reply to such a status shows the post it
  answers.
- Gemini 4 Neon joins the About page's shown development models, and
  Gemini 4 Hydrogen moves behind the "+5" button.

</details>

<details>
<summary><strong>Operator console</strong></summary>

- Posts has a **Show posts deleted on X** switch, and its account filter
  lists the archive-only accounts after the synchronized ones.
- Works has a **Show deleted uploads** switch, on by default. Turned off, the
  Works page leaves out the uploads whose every video is deleted.
- Site has a **Media downloads** limit, the largest image the media step
  downloads; raising it queues the images that failed as too large again.
  **Largest video** does the same for X videos and GIFs, and `0` turns
  their downloads off.
- External posts lists the posts Kano replied to under **Replied to**, with
  links to the replies.

</details>

<details>
<summary><strong>Synchronization and extraction</strong></summary>

- X synchronization keeps the post a reply answers when the timeline lists it
  beside the reply, saves its images and translates it like a quoted post,
  within the translation lookback.
- Translation takes Kano's replies to other accounts within the translation
  lookback, unless the operator hides them.
- X synchronization dates a new repost by the repost itself: it reads the
  account's newest statuses from vxtwitter for the repost's own ID and time,
  which the FxTwitter timeline leaves out, so Past posts shows when Kano
  reposted it rather than an estimate.

</details>

<details>
<summary><strong>Runtime and development</strong></summary>

- Startup drops the unused `posts_account_handle_idx` and
  `posts_published_at_idx` from a stored snapshot; schedule extraction orders
  posts by their published instant, which `posts_instant_idx` carries. No
  stored row changes.
- The X reference archive import writes the own accounts' posts as the
  archive keeps them, with their quotes, reply targets and media files, every
  account's reposts dated by the repost, and retires the earlier versions of
  edited posts; posts the operator deleted and deletions the board recorded
  stay.
- Dependencies update: `modernc.org/sqlite` 1.63.0, `lucide-react` 1.78.0,
  `tailwind-merge` 3.7.1 and `actions/setup-go` 7.1.0.

</details>
