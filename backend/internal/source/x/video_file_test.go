package x

import (
	"reflect"
	"testing"
)

// Every path records beside a video's or GIF's thumbnail the MP4 file it
// plays, without the variant tag: the detail answer's media_extended url,
// the timeline's best variant, the X API's best variant. A photo has none,
// and a stored payload reads the same files again.
func TestVideoFilesFollowEverySourcePath(t *testing.T) {
	clip := "https://video.twimg.com/ext_tw_video/1/pu/vid/avc1/1280x720/clip.mp4"
	loop := "https://video.twimg.com/tweet_video/loop.mp4"
	want := []string{"", clip, loop}

	detail := decodedJSON(t, `{"tweetID":"1900000000000000830","text":"media","date_epoch":1792540800,"user_screen_name":"kano",
		"media_extended":[{"type":"image","url":"https://pbs.twimg.com/media/still.jpg"},
			{"type":"video","url":"`+clip+`?tag=12","thumbnail_url":"https://pbs.twimg.com/ext_tw_video_thumb/1/clip.jpg"},
			{"type":"gif","url":"`+loop+`","thumbnail_url":"https://pbs.twimg.com/tweet_video_thumb/loop.jpg"}],
		"qrt":{"tweetID":"1900000000000000831","text":"quoted","date_epoch":1792537200,"user_screen_name":"other",
			"media_extended":[{"type":"video","url":"https://video.twimg.com/amplify_video/2/vid/avc1/q.mp4?tag=14","thumbnail_url":"https://pbs.twimg.com/amplify_video_thumb/2/q.jpg"}]}}`)
	post := Normalize(detail, "1900000000000000830", "kano")
	if post == nil || !reflect.DeepEqual(post.MediaVideoURLs, want) {
		t.Fatalf("detail videos=%q", post.MediaVideoURLs)
	}
	if q := post.Quote; q == nil || !reflect.DeepEqual(q.MediaVideoURLs, []string{"https://video.twimg.com/amplify_video/2/vid/avc1/q.mp4"}) {
		t.Fatalf("detail quote=%+v", post.Quote)
	}
	if got := OwnVideos(detail); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored detail videos=%q", got)
	}

	page, err := parseTimelineStatuses([]byte(`{"code":200,"results":[{"id":"1900000000000000832","text":"media","created_timestamp":1792540800,
		"author":{"screen_name":"kano","name":"Kano"},
		"media":{"all":[{"type":"photo","url":"https://pbs.twimg.com/media/still.jpg?name=orig"},
			{"type":"video","url":"https://video.twimg.com/ext_tw_video/1/pu/vid/avc1/640x360/clip.mp4","thumbnail_url":"https://pbs.twimg.com/ext_tw_video_thumb/1/clip.jpg",
				"variants":[{"content_type":"application/x-mpegURL","url":"https://video.twimg.com/ext_tw_video/1/pu/pl/clip.m3u8"},
					{"content_type":"video/mp4","bitrate":832000,"url":"https://video.twimg.com/ext_tw_video/1/pu/vid/avc1/640x360/clip.mp4?tag=12"},
					{"content_type":"video/mp4","bitrate":2176000,"url":"`+clip+`?tag=12"}]},
			{"type":"gif","url":"`+loop+`","thumbnail_url":"https://pbs.twimg.com/tweet_video_thumb/loop.jpg"}]}}],
		"cursor":{"bottom":""}}`), "kano")
	if err != nil || len(page.Statuses) != 1 || page.Statuses[0].Post == nil {
		t.Fatalf("timeline page=%+v err=%v", page, err)
	}
	timeline := page.Statuses[0].Post
	if !reflect.DeepEqual(timeline.MediaVideoURLs, want) {
		t.Fatalf("timeline videos=%q", timeline.MediaVideoURLs)
	}
	if again := Normalize(timeline.Raw, timeline.ID, "kano"); !reflect.DeepEqual(again.MediaVideoURLs, want) {
		t.Fatalf("stored timeline videos=%q", again.MediaVideoURLs)
	}

	answer := decodedJSON(t, `{"data":[{"id":"1900000000000000833","author_id":"1","created_at":"2026-10-20T00:00:00.000Z","text":"media",
		"attachments":{"media_keys":["m1","m2","m3"]}}],
		"includes":{"users":[{"id":"1","username":"kano","name":"Kano"}],
			"media":[{"media_key":"m1","type":"photo","url":"https://pbs.twimg.com/media/still.jpg"},
				{"media_key":"m2","type":"video","preview_image_url":"https://pbs.twimg.com/ext_tw_video_thumb/1/clip.jpg",
					"variants":[{"bit_rate":2176000,"content_type":"video/mp4","url":"`+clip+`?tag=12"},
						{"bit_rate":832000,"content_type":"video/mp4","url":"https://video.twimg.com/ext_tw_video/1/pu/vid/avc1/640x360/clip.mp4?tag=12"},
						{"content_type":"application/x-mpegURL","url":"https://video.twimg.com/ext_tw_video/1/pu/pl/clip.m3u8?tag=12"}]},
				{"media_key":"m3","type":"animated_gif","preview_image_url":"https://pbs.twimg.com/tweet_video_thumb/loop.jpg",
					"variants":[{"bit_rate":0,"content_type":"video/mp4","url":"`+loop+`"}]}]},
		"meta":{"result_count":1}}`)
	posts, _, _, err := APIPosts(answer, "kano")
	if err != nil || len(posts) != 1 || !reflect.DeepEqual(posts[0].MediaVideoURLs, want) {
		t.Fatalf("api posts=%+v err=%v", posts, err)
	}
	if videos := posts[0].Raw["mediaVideos"]; !reflect.DeepEqual(videos, []any{"", clip, loop}) {
		t.Fatalf("api raw videos=%v", videos)
	}
	if again := Normalize(posts[0].Raw, posts[0].ID, "kano"); !reflect.DeepEqual(again.MediaVideoURLs, want) {
		t.Fatalf("stored api videos=%q", again.MediaVideoURLs)
	}
}

// Only an MP4 file on X's video CDN is a video file; a stored list cannot
// give a photo one.
func TestVideoFileURLAcceptsOnlyTheVideoCDNsMP4Files(t *testing.T) {
	for raw, want := range map[string]string{
		"https://video.twimg.com/tweet_video/loop.mp4?tag=12": "https://video.twimg.com/tweet_video/loop.mp4",
		"https://VIDEO.twimg.com/tweet_video/loop.MP4":        "https://video.twimg.com/tweet_video/loop.MP4",
		"https://video.twimg.com/ext_tw_video/1/pu/pl/a.m3u8": "",
		"http://video.twimg.com/tweet_video/loop.mp4":         "",
		"https://pbs.twimg.com/tweet_video/loop.mp4":          "",
		"https://video.twimg.com.invalid/tweet_video/a.mp4":   "",
		"https://video.twimg.com:8443/tweet_video/loop.mp4":   "",
		"": "",
	} {
		if got := videoFileURL(raw); got != want {
			t.Errorf("videoFileURL(%q)=%q, want %q", raw, got, want)
		}
	}
	stored := map[string]any{"mediaURLs": []any{"https://pbs.twimg.com/media/a.jpg"}, "mediaKinds": []any{"photo"},
		"mediaVideos": []any{"https://video.twimg.com/tweet_video/loop.mp4"}}
	if got := OwnVideos(stored); !reflect.DeepEqual(got, []string{""}) {
		t.Fatalf("photo videos=%q", got)
	}
}
