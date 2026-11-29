# Unreleased

<details>
<summary><strong>Runtime and development</strong></summary>

- Startup drops the unused `posts_account_handle_idx` and
  `posts_published_at_idx` from a stored snapshot; schedule extraction orders
  posts by their published instant, which `posts_instant_idx` carries. No
  stored row changes.

</details>
