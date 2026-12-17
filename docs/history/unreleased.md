# Unreleased

<details>
<summary><strong>Public pages</strong></summary>

- Works filters count what each choice would show with the search and the
  other filters applied, so the separate result count under them is gone.
  A section's choices share one outlined track, and the Uploads narrowings
  (Not on an album, Members only, Deleted) sit below it as check boxes with
  a **Clear** that resets the filters and the search.
- The post archive offers an archive-only account only while it lists
  something of the account's, so an account whose posts X no longer has gets
  no empty card while those posts are hidden.
- The All view's Shorts rail on phones holds four cards instead of six.
- An update that lands while the board, the calendar, an archive or the
  Works page is being read is picked up by the next reload instead of being
  missed until the following change.
- The board's latest post is always one of the board's own accounts': with
  none, it shows no latest post rather than a promoted one.
- The schedule shows a broadcast on air at the same moment the board does.
- While the board's snapshot reads fail, a revision stream that keeps
  reconnecting waits for the 8 to 60 second backoff instead of reading the
  snapshot on every reconnect.
- GPT-6.3-Astra joins the About page's shown development models, and
  GPT-6.2-Sol moves behind the "+6" button.

</details>

<details>
<summary><strong>Operator console</strong></summary>

- Confirming an event that another operator action deletes meanwhile
  answers not found and leaves it deleted, instead of bringing it back.

</details>

<details>
<summary><strong>Synchronization and extraction</strong></summary>

- A reprocess request made while the post's model call runs stays queued on
  the route it names, whatever the call's outcome, and the next scan runs
  it.
- A schedule extraction whose run lost its workflow lease to a recovered
  run writes no events, evidence, image verdict or dashboard revision, and
  stops without asking the model again.
- An event retired automatically when its posts stop listing it, or when its
  post is deleted, also undoes the operator's merges into it, as deleting it
  does, so a merged entry is shown again instead of staying hidden behind it.
- A model's suspected cancellation that names a merged duplicate lands on the
  event it is merged into, so it shows on the boards and in the Review queue.
- A run that reaches its time limit while a step waits for another attempt
  after a rate limit, or before its next step starts, fails that step as
  retryable, so the operator can retry the run instead of finding every
  remaining step blocked.

</details>

<details>
<summary><strong>Runtime and development</strong></summary>

- `kano-go x-archive import` adds the archive's machine translations to the
  locales the board has none for, and `-keep-stored` leaves the posts and
  reposts the board already stores as they are.
- The backend and the release image build with Go 1.26.12, which fixes
  `net/http` CPU exhaustion in HTTP/2 trailer handling (GO-2026-7052) and
  IDNA processing (GO-2026-7051), and HTTP/2 connections through an HTTPS
  proxy being pooled under the target's authority (GO-2026-7049).

</details>
