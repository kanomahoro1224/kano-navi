# Unreleased

<details>
<summary><strong>Upgrade notes</strong></summary>

- `backend/internal/works/videos.json` may give a niconico video a `cover`:
  an address on `*.hdslb.com` that the media step downloads for the Works
  page instead of looking the video up on niconico. Bilibili covers already
  use this host.
- Works covers gain 36 packaged upload images. Install them in `data/works/`
  with the release, from a fresh `npm run works:package` or the
  `works-uploads.tar` archive; until then those uploads show their cached
  thumbnail. `GET /api/works/upload-list` adds `cover` to each upload.
- `GET /api/works/upload-list` adds `gone`, the platforms whose video of an
  upload is deleted, `archives`, the Wayback copy of a deleted niconico
  video's or TmBox track's page, and `tmbox`, the upload's TmBox track
  number, to each upload. `gone` may name `tmbox`.
- `backend/internal/works/videos.json` gives an upload with a packaged cover
  its file name as `packaged`. While that file is in `data/works/`, the media
  step makes no lookup or download for the upload.

</details>

<details>
<summary><strong>Operator console</strong></summary>

- The Works page counts an upload whose packaged cover is installed as
  covered, as visitors see it, so only uploads that really show no cover
  are listed.

</details>

<details>
<summary><strong>Runtime and development</strong></summary>

- `npm run archive:pack` packs the Works, Journey and LINE BLOG images and
  their copies into reproducible archives with their checksums: the same
  files always give the same archive.

</details>

<details>
<summary><strong>Public pages</strong></summary>

- Recent Posts no longer stretches a short post to the height of an image
  post beside it: each post is as tall as its content, packed into the
  column that ends highest with the newest across the top, and a short post
  of words alone reads larger. On a day of short posts up to nine show.

- A YouTube reservation made private or removed before it airs is taken
  down at once: it leaves the top of the board and the reservations, and its
  schedule entry, including the calendar subscription, reads as cancelled
  without waiting for the maintainer. It comes back if the video is made
  public again. A stream made private after it aired keeps its state.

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

- Works lists Kano's posts on TmBox, the closed audio site she used in 2012
  and 2013, each linking to its archived page: ギー太に首ったけ,
  ドレミファロンド, EARTH DAY, ルートスフィア, U&I, 僕は初音ミクとキスをした
  and an untitled 鹿乃が男の子になったそうです. Having no video, they show as
  CD cases printed with their titles, a disc sliding out as on TmBox. Her
  TmBox preview of
  妄想メランコリー joins its niconico upload. More niconico uploads join the
  list: the deleted ネコネコ☆スーパーフィーバーナイト, あいからかいあ and
  光の旋律, the choruses Smiling ～Show Time！～, スノートリック and
  メイドの星からS・O・S, ようかい体操第一 with 96猫, and the short version of
  サイダーの海's original 遥かな海に孵る that Kano sang, with niconico's
  960×540 thumbnail as its cover.

- Works lists 316 uploads: 宝物はひとつだけあればいい and はっぴーらいふ
  with ろん join it, the 2020 Bilibili cover is listed as ヨルシカ's
  ただ君に晴れ, それはきっと夏だった is an original, and はっぴーらいふ's
  title track links to its YouTube upload.

- Five more niconico uploads join Works: her deleted 光の旋律 cover, the
  chorus videos Smiling ～Show Time！～, スノートリック and
  メイドの星からS・O・S posted on other singers' accounts, and
  ようかい体操第一 with 96猫.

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
- Two deleted niconico covers whose thumbnails no archive kept show
  third-party images instead: 恋の特急みらくるメッセンジャー！ a frame of a
  2010 Youku re-upload, and 君の知らない物語 the illustration by ちるこ its
  video showed, as e-shuushuu kept it.

- YouTube thumbnails, including the Works page's upload covers, use the
  1280×720 image when YouTube has one, even where the feed names the 480×360
  one. Thumbnails cached smaller are checked for a larger size, first after
  30 days and then less often as they age, so existing ones improve without
  a refresh.

</details>
