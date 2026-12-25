# Unreleased

<details>
<summary><strong>Synchronization and extraction</strong></summary>

- An upcoming YouTube premiere is recognized before it airs even when the Data
  API reports no length for it: the YouTube step asks its watch page, at most
  once every six hours. Until then it counted as a stream, so the posts
  announcing it stayed on the schedule as entries of their own.
- A release that a Bilibili post announces without naming a platform merges
  into the only YouTube release starting within 30 minutes of it, as an X
  post's does. A schedule image posted on both X and Bilibili no longer lists
  the same song three times.
- A YouTube stream made private or removed while on air, such as a waiting room
  started by mistake, reads as over at once instead of staying on air on the
  schedule for up to three hours.
- When a stream was taken down and another starts within 30 minutes, the posts
  announcing it merge into the one that can still be watched. Before, both
  counted, so the announcement stayed on the schedule as an entry of its own.

</details>
