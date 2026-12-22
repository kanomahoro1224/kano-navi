import type { Post, Translations } from "../types.ts"
import { tokyoClock, tokyoDay, type DateInput } from "../lib/tokyo-time.ts"

/** Kano's birthday, as the month and day of a "YYYY-MM-DD" key. */
const BIRTHDAY = "12-24"

/** Whether a "YYYY-MM-DD" Japan date is Kano's birthday. */
export function isBirthday(key: string) {
  return key.slice(5) === BIRTHDAY
}

/** The evening before, the birthday itself, or the day after. */
export type BirthdayScene = "eve" | "day" | "after"

/** Which part of the birthday an instant falls in, by Japan time. */
export function birthdayScene(value: DateInput): BirthdayScene | null {
  const day = tokyoDay(value)
  if (isBirthday(day)) return "day"
  if (day.slice(5) === "12-23" && tokyoClock(value) >= "18:00") return "eve"
  return day.slice(5) === "12-25" ? "after" : null
}

/** The share of an instant's Japan day still to come: 1 at 00:00, then less. */
export function dayLeft(value: DateInput) {
  const [hours, minutes] = tokyoClock(value).split(":").map(Number)
  return 1 - (hours * 60 + minutes) / 1440
}

/** A picture Kano posted on one of her birthdays. */
export interface BirthdayPicture {
  src: string
  width?: number | null
  /** The post that shows it, when that is not the one with the words. */
  href?: string
  /** The `object-position` that keeps its subject in the frame. */
  focus?: string
  /** Whoever her post names as its artist. */
  credit?: string
}

/** What Kano wrote on one birthday, in her words. */
export interface BirthdayWords {
  year: number
  publishedAt: string
  url: string
  text: string
  sourceLanguage?: string | null
  translations?: Translations
  picture?: BirthdayPicture
}

const status = (id: string) => `https://x.com/kano_2525/status/${id}`

const ai = (en: string | null, zh: string): Translations => ({
  ...(en ? { en: { text: en, origin: "machine" } } : null),
  "zh-CN": { text: zh, origin: "machine" },
})

/**
 * A post's image in the server's media cache. Its ID is the SHA-256 of the
 * image's address on X, so every instance that keeps the post has it there.
 */
const picture = (
  id: string,
  width: number,
  more?: Omit<BirthdayPicture, "src" | "width">,
): BirthdayPicture => ({ src: `/media/${id}`, width, ...more })

/**
 * One of Kano's own posts for each birthday, newest first, or a passage of a
 * longer one, with a picture she posted that day where there is one. Only
 * posts X still shows belong here.
 */
const pastBirthdays: BirthdayWords[] = [
  {
    year: 2025,
    publishedAt: "2025-12-23T16:15:04Z",
    url: status("2003499606861316487"),
    picture: picture(
      "a7b8c8f70456e6a86aec71928677e5ffbb7bad865bf0f39230f114c0c174493a",
      1200,
      { href: status("2003605839496818776") },
    ),
    text: "お誕生日おめでとう私！",
    sourceLanguage: "ja",
    translations: ai("Happy birthday to me!", "祝我生日快乐！"),
  },
  {
    year: 2024,
    publishedAt: "2024-12-23T20:12:44Z",
    url: status("1871287850060349874"),
    picture: picture(
      "07e1371a4711a4b3a6ffe16a48dad24a0e5f6f5be5653b9e800aafe8c3d0621a",
      1200,
      { focus: "50% 34%" },
    ),
    text: "お誕生日おめでとう自分",
    sourceLanguage: "ja",
    translations: ai("Happy birthday to me", "祝自己生日快乐"),
  },
  {
    year: 2023,
    publishedAt: "2023-12-23T20:18:06Z",
    url: status("1738655237857329432"),
    picture: picture(
      "4bbb8e80078be2fb9dc226be2a9f69dba6c45255b429cca409b0230b6aa89fa4",
      1200,
      { href: status("1738907132442075623") },
    ),
    text: "Happy Birthday to me〜🎄",
    sourceLanguage: "en",
    translations: ai(null, "祝我生日快乐〜🎄"),
  },
  {
    year: 2022,
    publishedAt: "2022-12-23T15:11:10Z",
    url: status("1606306428330704896"),
    picture: picture(
      "5bf824be387e7a0d26f58e1d4169ddc04b021420f7a2359aabb8f3e27f821d42",
      1142,
      { focus: "50% 12%" },
    ),
    text: "Merry Christmas＆Happy birthday",
    sourceLanguage: "en",
    translations: ai(null, "圣诞快乐＆生日快乐"),
  },
  {
    year: 2021,
    publishedAt: "2021-12-24T04:20:51Z",
    url: status("1474233584680845313"),
    picture: picture(
      "eb78f698269c63ca12dc589c37af6e6d8fbb3680d4c6109768804a4b58025390",
      1050,
      { focus: "50% 4%" },
    ),
    text: "Happy birthday to me!!",
    sourceLanguage: "en",
    translations: ai(null, "祝我生日快乐！！"),
  },
  {
    year: 2020,
    publishedAt: "2020-12-23T15:49:12Z",
    url: status("1341772854879252480"),
    picture: picture(
      "bfd310e93569a74e2f5c748a92a51393bd7c5dfa79de4c8abc601e9023ad8197",
      400,
      {
        href: status("1342034964762652672"),
        focus: "50% 42%",
        credit: "絵 @hechima10040",
      },
    ),
    text: "お誕生日おめでとうありがとう",
    sourceLanguage: "ja",
    translations: ai(
      "Thank you for all the happy birthdays",
      "谢谢大家的生日快乐",
    ),
  },
  {
    year: 2019,
    publishedAt: "2019-12-23T18:33:15Z",
    url: status("1209180183120371712"),
    picture: picture(
      "fec22080c4ec1eff010c0a3f18b41090338b48581db4c75eb21b6e9d21c306fd",
      1200,
      { href: "https://x.com/kano_hanayori/status/1209386967978274817" },
    ),
    text: "たくさんのお誕生日おめでとうありがとうございます。一年で一番幸せな日だね。",
    sourceLanguage: "ja",
    translations: ai(
      "Thank you so much for all the birthday wishes. It really is the happiest day of the year, isn't it.",
      "非常感谢大家的生日祝福。这是一年中最幸福的一天呢。",
    ),
  },
  {
    year: 2018,
    publishedAt: "2018-12-24T13:18:22Z",
    url: status("1077191757517881344"),
    text: "いっぱいの幸せをみんなからこうして今日もいただいたので、また一年かけて少しずつみんなにお返しできるように楽しくがんばります！！",
    sourceLanguage: "ja",
    translations: ai(
      "You gave me so much happiness today, so over the next year I'll work hard, cheerfully, to give some of it back to everyone, little by little!!",
      "今天大家给了我满满的幸福，所以接下来的一年里，我会开开心心地一点点努力回报大家！！",
    ),
  },
  {
    year: 2017,
    publishedAt: "2017-12-24T14:51:08Z",
    url: status("944943532053217280"),
    text: "世界中の子どもにプレゼントをくばる運転手のバイトしてきます🦌",
    sourceLanguage: "ja",
    translations: ai(
      "I'm off to my part-time job as a driver delivering presents to children all over the world 🦌",
      "我要去打工，当给全世界的孩子们送礼物的司机🦌",
    ),
  },
  {
    year: 2016,
    publishedAt: "2016-12-24T13:41:56Z",
    url: status("812654545226514436"),
    picture: picture(
      "7ecf5a637c80c07e78ce70e11f26d10a84e92d8986f13b220b5558ba7a3dbe9e",
      2048,
    ),
    text: "お誕生日プレゼントにPS4とトリコもらったあああずっと欲しくて迷いに迷ってたから本当に嬉しい〜お兄ちゃんありがとう！ケーキ食べたらやるぞお(*'▽'*)",
    sourceLanguage: "ja",
    translations: ai(
      "For my birthday I got a PS4 and The Last Guardian!! I'd wanted them for ages and kept going back and forth, so I'm really happy~ Thank you, big brother! Once I've had cake I'm gonna play (*'▽'*)",
      "生日礼物收到了PS4和《最后的守护者》！！一直很想要，纠结了好久，所以真的好开心～哥哥谢谢你！吃完蛋糕就去玩咯(*'▽'*)",
    ),
  },
  {
    year: 2015,
    publishedAt: "2015-12-23T15:13:12Z",
    url: status("679681166463635456"),
    text: "＼ハッピーバースデイトゥーミー／",
    sourceLanguage: "ja",
    translations: ai("\\ Happy birthday to me /", "＼祝我生日快乐／"),
  },
  {
    year: 2014,
    publishedAt: "2014-12-24T07:10:28Z",
    url: status("547650499441197056"),
    text: "さてさてそろそろサンタのおじちゃんのそりをひくバイトに行く支度をするかねよ",
    sourceLanguage: "ja",
    translations: ai(
      "Well, I should get ready to go to my part-time job pulling Santa's sleigh...",
      "那么，差不多该准备去打工，拉圣诞老人的雪橇了……",
    ),
  },
  {
    year: 2013,
    publishedAt: "2013-12-23T23:49:51Z",
    url: status("415268042617012224"),
    text: "鹿さんは今から世界中の子どもたちを笑顔にするためにサンタさんのソリをひいてきます。年に一回のバイトです。",
    sourceLanguage: "ja",
    translations: ai(
      "Deer-san is off to pull Santa's sleigh to bring smiles to children all over the world. It's a once-a-year part-time job.",
      "鹿さん现在要去拉圣诞老人的雪橇，为全世界的孩子们带去笑容。这是一年一次的兼职。",
    ),
  },
]

/** The posts the sleigh opens: getting ready for its once-a-year job on the
 * eve, and the job itself from then on. */
export const readyPostUrl = status("547650499441197056")
export const sleighPostUrl = status("415268042617012224")

const birthdayWords = /誕生日|バースデ|birth\s?day|生日/iu

const photoOf = (post: Post) =>
  post.media.find(
    ({ kind = "photo", status, url }) =>
      kind === "photo" && status === "ready" && url,
  )

/**
 * The first of Kano's own posts on the board that names her birthday on the
 * day itself, with the first photo such a post holds; the snapshot gives them
 * as soon as she has written them.
 */
function wordsOn(day: string, posts: Post[]): BirthdayWords | null {
  const own = posts
    .filter(
      (item) =>
        !item.promoted &&
        !item.deletedOnX &&
        tokyoDay(item.publishedAt) === day &&
        birthdayWords.test(item.text),
    )
    .sort((a, b) => Date.parse(a.publishedAt) - Date.parse(b.publishedAt))
  const [post] = own
  if (!post) return null
  const pictured = own.find(photoOf) ?? post
  const photo = photoOf(pictured)
  return {
    year: Number(day.slice(0, 4)),
    publishedAt: post.publishedAt,
    url: post.url,
    text: post.text,
    sourceLanguage: post.sourceLanguage,
    translations: post.translations,
    picture: photo?.url
      ? {
          src: photo.url,
          width: photo.width,
          href: pictured === post ? undefined : pictured.url,
        }
      : undefined,
  }
}

/**
 * Each birthday up to `day` (a "YYYY-MM-DD" birthday), newest first. The
 * day's own words are null until she has written them.
 */
export function birthdayTimeline(
  day: string,
  posts: Post[],
): { year: number; words: BirthdayWords | null }[] {
  const year = Number(day.slice(0, 4))
  return [
    { year, words: wordsOn(day, posts) },
    ...pastBirthdays
      .filter((words) => words.year < year)
      .map((words) => ({ year: words.year, words })),
  ]
}
