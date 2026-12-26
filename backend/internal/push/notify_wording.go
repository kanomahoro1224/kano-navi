package push

import (
	"fmt"
	"strings"
)

// TestNotification is the message the console sends to prove delivery on one
// device. It carries no update and opens the Recent screen.
func TestNotification(locale string) Notification {
	title, body := testWording(normalizeLocale(locale))
	return Notification{Title: title, Body: body, Route: "recent", Notify: 1}
}

func androidTestNotification(locale string) Notification {
	notification := TestNotification(locale)
	switch locale {
	case "zh-Hant":
		notification.Body = "這是傳送到這台裝置的 Android 測試通知。"
	case "ja":
		notification.Body = "この端末への Android テスト通知です。"
	case "en":
		notification.Body = "This is an Android test notification for this device."
	default:
		notification.Body = "这是一条发送到本机的 Android 测试通知。"
	}
	return notification
}

func testWording(locale string) (string, string) {
	switch locale {
	case "zh-Hant":
		return "推送測試", "這台裝置的華為推送鏈路正常"
	case "ja":
		return "テスト通知", "この端末へのプッシュ配信は正常です"
	case "en":
		return "Test notification", "Huawei Push Kit is delivering to this device."
	default:
		return "推送测试", "这台设备的华为推送链路正常"
	}
}

// wording renders the title and body in one language. The title reads
// "{author} 在 {platform} {action}" so the shade tells both who posted and
// where, without the user having to open the App first.
func wording(update Update, locale string) (string, string) {
	line := title(update, locale)
	detailText := detail(update, locale)
	if detailText == "" {
		// Push Kit refuses a notification without a body (80100003), so an
		// update that carries no title and no text still says what happened.
		detailText = fallbackDetail(update.Kind, locale)
	}
	return line, detailText
}

// fallbackDetail is the second line of an update with no wording of its own,
// such as a live room that changed its cover.
func fallbackDetail(kind, locale string) string {
	switch locale {
	case "ja":
		if kind == "live_update" {
			return "配信ルームの情報が更新されました"
		}
		return "詳細はアプリでご確認ください"
	case "en":
		if kind == "live_update" {
			return "The live room details changed"
		}
		return "Open the app for details"
	case "zh-Hant":
		if kind == "live_update" {
			return "直播間資訊有更新"
		}
		return "詳情請在 App 中查看"
	default:
		if kind == "live_update" {
			return "直播间信息有更新"
		}
		return "详情请在 App 中查看"
	}
}

// title assembles the first line. Each language keeps its own word order:
// Chinese puts the platform after "在", Japanese before the verb with "で",
// English trails the platform. A missing author or platform is dropped whole
// so no stray particle or doubled space survives.
func title(update Update, locale string) string {
	author := strings.TrimSpace(update.Author)
	platform := platformLabel(update.Platform, locale)
	action := headline(update.Kind, locale)
	switch locale {
	case "ja":
		// 鹿乃がYouTubeでライブ配信を始めました
		place := ""
		if platform != "" {
			place = platform + "で"
		}
		return connect(author, "が", place, "", action, "")
	case "en":
		// Kano posted a new video on YouTube
		place := ""
		if platform != "" {
			place = " on " + platform
		}
		return connect(author, " ", action, place)
	default:
		// 鹿乃 在 B站 投稿了新视频~
		place := ""
		if platform != "" {
			place = "在 " + platform
		}
		return connect(author, " ", place, " ", action, "")
	}
}

// connect joins value/glue pairs, skipping empty values together with their
// glue.
func connect(pairs ...string) string {
	var builder strings.Builder
	for index := 0; index+1 < len(pairs); index += 2 {
		value := strings.TrimSpace(pairs[index])
		if value == "" {
			continue
		}
		builder.WriteString(value)
		builder.WriteString(pairs[index+1])
	}
	return strings.TrimSpace(builder.String())
}

// platformLabel is the short name shown in the title. Chinese keeps the
// colloquial "B站" and "YT"; Japanese and English spell the services out.
func platformLabel(platform, locale string) string {
	name := strings.ToLower(strings.TrimSpace(platform))
	switch name {
	case "twitter", "x":
		return "X"
	case "youtube":
		if locale == "ja" || locale == "en" {
			return "YouTube"
		}
		return "YT"
	case "bilibili":
		if locale == "ja" || locale == "en" {
			return "Bilibili"
		}
		return "B站"
	default:
		return strings.TrimSpace(platform)
	}
}

// headline picks the action phrase for the language.
func headline(kind, locale string) string {
	switch locale {
	case "ja":
		return headlineJa(kind)
	case "zh-Hant":
		return headlineHant(kind)
	case "en":
		return headlineEn(kind)
	default:
		return headlineHans(kind)
	}
}

func headlineHans(kind string) string {
	switch kind {
	case "repost":
		return "转推了动态~"
	case "quote":
		return "引用了一条动态~"
	case "live_schedule":
		return "发布了直播预告~"
	case "live_start":
		return "的直播开始啦~"
	case "live_end":
		return "的直播结束了。"
	case "live_update":
		return "修改了直播间信息"
	case "shorts":
		return "投稿了短视频~"
	case "video":
		return "投稿了新视频~"
	default:
		return "的动态更新啦~"
	}
}

func headlineHant(kind string) string {
	switch kind {
	case "repost":
		return "轉推了動態~"
	case "quote":
		return "引用了一條動態~"
	case "live_schedule":
		return "發布了直播預告~"
	case "live_start":
		return "的直播開始啦~"
	case "live_end":
		return "的直播結束了。"
	case "live_update":
		return "修改了直播間資訊"
	case "shorts":
		return "投稿了短影音~"
	case "video":
		return "投稿了新影片~"
	default:
		return "的動態更新啦~"
	}
}

func headlineJa(kind string) string {
	switch kind {
	case "repost":
		return "リポストしました"
	case "quote":
		return "引用ポストしました"
	case "live_schedule":
		return "ライブ配信を予定しています"
	case "live_start":
		return "ライブ配信を始めました"
	case "live_end":
		return "ライブ配信が終了しました"
	case "live_update":
		return "ライブ配信情報を更新しました"
	case "shorts":
		return "ショート動画を投稿しました"
	case "video":
		return "新しい動画を投稿しました"
	default:
		return "ポストしました"
	}
}

func headlineEn(kind string) string {
	switch kind {
	case "repost":
		return "reposted"
	case "quote":
		return "quoted a post"
	case "live_schedule":
		return "scheduled a live stream"
	case "live_start":
		return "went live"
	case "live_end":
		return "ended the stream"
	case "live_update":
		return "updated the stream details"
	case "shorts":
		return "posted a Short"
	case "video":
		return "posted a new video"
	default:
		return "posted"
	}
}

// detail is the second line: a finished stream's length, else the video or
// stream title, else the post body. Empty leaves the caller's fallback.
func detail(update Update, locale string) string {
	if update.Kind == "live_end" {
		return durationText(update.DurationSeconds, locale)
	}
	if title := strings.TrimSpace(update.Title); title != "" {
		return oneLine(title, 120)
	}
	return oneLine(update.Text, 120)
}

// liveEndDetail is a finished stream's body: its length, or the fallback
// while the length is unknown.
func liveEndDetail(update Update, locale string) string {
	if text := durationText(update.DurationSeconds, locale); text != "" {
		return text
	}
	return fallbackDetail(update.Kind, locale)
}

// durationText spells a stream's length in the reader's language with hours,
// minutes and seconds all present: hours unpadded, minutes and seconds two
// digits ("直播总时长：2小时05分钟08秒"). A length of zero or less is unknown and
// gives no text.
func durationText(seconds int, locale string) string {
	if seconds <= 0 {
		return ""
	}
	h, m, sec := seconds/3600, seconds%3600/60, seconds%60
	switch locale {
	case "ja":
		return fmt.Sprintf("配信時間：%d時間%02d分%02d秒", h, m, sec)
	case "en":
		return fmt.Sprintf("Total stream time: %dh %02dm %02ds", h, m, sec)
	case "zh-Hant":
		return fmt.Sprintf("直播總時長：%d小時%02d分鐘%02d秒", h, m, sec)
	default:
		return fmt.Sprintf("直播总时长：%d小时%02d分钟%02d秒", h, m, sec)
	}
}

// oneLine flattens whitespace so a multi-line body cannot stretch the shade
// entry past its two-line limit.
func oneLine(value string, limit int) string {
	fields := strings.Fields(value)
	flattened := strings.Join(fields, " ")
	if flattened == "" {
		return ""
	}
	return clip(flattened, limit)
}
