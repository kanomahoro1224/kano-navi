# Unreleased

<details>
<summary><strong>Upgrade notes</strong></summary>

- `backend/internal/works/videos.json` may give a niconico video a `cover`:
  an address on `*.hdslb.com` that the media step downloads for the Works
  page instead of looking the video up on niconico. Bilibili covers already
  use this host.
- Works covers gain 30 packaged upload images. Install them in `data/works/`
  with the release, from a fresh `npm run works:package` or the
  `works-uploads.tar` archive; until then those uploads show their cached
  thumbnail. `GET /api/works/upload-list` adds `cover` to each upload.
- `GET /api/works/upload-list` adds `gone`, the platforms whose video of an
  upload is deleted, and `archives`, the Wayback copy of a deleted niconico
  video's page, to each upload.

</details>

<details>
<summary><strong>Public pages</strong></summary>

- Works lists 41 more uploads, mostly deleted niconico covers from 2010–2012
  found through archived copies of her pages:
  - covers from Kano's 歌ってみた mylist, starting with her first upload,
    恋愛サーキュレーション;
  - リフレクション, ショコラ, ホノカ, 恋の特急みらくるメッセンジャー！,
    東京テディベア and 怪盗・窪園チヨコは絶対ミスらない;
  - the ラストループ video from 終末一般論.

  Also new: the bilibili 直播歌曲CUT合集, three 2021 playing-and-singing
  clips, the SHOWROOM YuNi＆鹿乃コラボ songs, collaborations posted on
  partners' accounts and her 創聖のアクエリオン cover. Five members-only
  YouTube videos are niconico recordings, so they now sit under their
  niconico dates: Human, ARPK, GO!GO!MANIAC, 妄想感傷代償連盟 and
  コネクト - DANCE mix -. ばんび～の's リフレクション links to its niconico
  upload.

- Four deleted niconico covers show their original thumbnails again:
  虹色アフタヌーン, The cherry blossom front, ウソナキスト and ストロボラスト.
  Each image is a Bilibili reupload's cover, checked against an archived
  copy of the niconico thumbnail.

- Twelve uploads whose video sites keep only a small thumbnail show a large
  official image instead, packaged with the Works covers: niconico's own
  full-size thumbnail for six 2022 uploads, YouTube's for 奏, and Kano's
  Bilibili cover for 今をかける少女, ハイタ, 灰と境界, 指切りげんまん and
  ルカルカ☆ナイトフィーバー.
- Deleted niconico uploads that had no cover show their own thumbnail as
  the Wayback Machine kept it, at niconico's original 130×100.

- YouTube thumbnails, including the Works page's upload covers, use the
  1280×720 image when YouTube has one, even where the feed names the 480×360
  one. Thumbnails cached smaller are checked for a larger size every 30 days,
  so existing ones improve without a refresh.

</details>
