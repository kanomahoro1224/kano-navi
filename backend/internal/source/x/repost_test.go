package x

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestTimelineListsRepostsApartFromOwnStatuses(t *testing.T) {
	at := time.Date(2026, 10, 20, 3, 0, 0, 0, time.UTC)
	own := statusFixture{id: "1900000000000000400", text: "own", at: at}
	reposted := statusFixture{id: "1900000000000000401", text: "agency notice", at: at.Add(-time.Hour), author: "agency_synthetic",
		media: []mediaFixture{{kind: "photo", file: "https://pbs.twimg.com/media/notice.jpg"}}}
	repost := reposted.timeline()
	repost["reposted_by"] = map[string]any{"screen_name": "Kano", "name": "Synthetic"}
	// Another author's status that names no repost of the account is skipped.
	stray := statusFixture{id: "1900000000000000402", text: "stray", at: at, author: "someone"}.timeline()
	strayRepost := statusFixture{id: "1900000000000000403", text: "other repost", at: at, author: "someone"}.timeline()
	strayRepost["reposted_by"] = "other_account"
	page, err := parseTimelineStatuses([]byte(fxPage(t, "next", own.timeline(), repost, stray, strayRepost)), "kano")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Statuses) != 1 || page.Statuses[0].ID != own.id {
		t.Fatalf("statuses=%+v", page.Statuses)
	}
	if len(page.Reposts) != 1 {
		t.Fatalf("reposts=%+v", page.Reposts)
	}
	r := page.Reposts[0]
	if r.ID != reposted.id || r.Author != "agency_synthetic" || r.Status == nil {
		t.Fatalf("repost=%+v", r)
	}
	// The reposted status maps as a quote of it would.
	quoting, err := parseTimelineStatuses([]byte(fxPage(t, "", statusFixture{id: "1900000000000000404", text: "これ", at: at, quote: &reposted}.timeline())), "kano")
	if err != nil || len(quoting.Statuses) != 1 || quoting.Statuses[0].Post == nil {
		t.Fatalf("quoting page=%+v err=%v", quoting, err)
	}
	if want := quoting.Statuses[0].Post.Quote; quoteSummary(t, r.Status) != quoteSummary(t, want) {
		t.Fatalf("status=%s want=%s", quoteSummary(t, r.Status), quoteSummary(t, want))
	}
}

func TestAPIRepostsReadRetweetedReferences(t *testing.T) {
	own := statusFixture{id: "1900000000000000500", text: "own", at: time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)}
	answer := apiAnswer(t, "", own)
	ownAuthor := answer["data"].([]any)[0].(map[string]any)["author_id"]
	answer["data"] = append(answer["data"].([]any),
		map[string]any{"id": "1900000000000000501", "author_id": ownAuthor, "created_at": "2026-10-20T00:00:00.000Z", "text": "RT @agency_synthetic: notice",
			"referenced_tweets": []any{map[string]any{"type": "retweeted", "id": "1900000000000000001"}}},
		// A retweet whose status X did not return keeps only the link.
		map[string]any{"id": "1900000000000000502", "author_id": ownAuthor, "created_at": "2026-10-20T00:00:00.000Z", "text": "RT @gone: x",
			"referenced_tweets": []any{map[string]any{"type": "retweeted", "id": "1900000000000000002"}}})
	includes := answer["includes"].(map[string]any)
	includes["users"] = append(includes["users"].([]any), map[string]any{"id": "9001", "username": "agency_synthetic", "name": "Agency"})
	includes["tweets"] = append(list(includes["tweets"]), map[string]any{"id": "1900000000000000001", "author_id": "9001", "created_at": "2026-10-19T00:00:00.000Z", "text": "notice"})
	var payload map[string]any
	if err := json.Unmarshal(decoded(t, answer), &payload); err != nil {
		t.Fatal(err)
	}
	reposts := APIReposts(payload, "kano")
	if len(reposts) != 2 {
		t.Fatalf("reposts=%+v", reposts)
	}
	if r := reposts[0]; r.ID != "1900000000000000001" || r.RetweetID != "1900000000000000501" || r.Author != "agency_synthetic" || r.Status == nil || r.Status.Text != "notice" {
		t.Fatalf("first=%+v status=%+v", r, r.Status)
	}
	if r := reposts[1]; r.ID != "1900000000000000002" || r.RetweetID != "1900000000000000502" || r.Author != "" || r.Status != nil {
		t.Fatalf("second=%+v", r)
	}
	// The posts themselves still leave the reposts out.
	if posts, _, _, err := APIPosts(payload, "kano"); err != nil || len(posts) != 1 {
		t.Fatalf("posts=%+v err=%v", posts, err)
	}
}

// retweetAnswer is a vxtwitter detail answer for an own account's repost:
// the reposting account as author, "RT @…" wording and the reposted status
// under retweet.
func retweetAnswer(id, by, original, author string) string {
	return `{"tweetID":"` + id + `","text":"RT @` + author + `: notice","date_epoch":1792540800,"user_screen_name":"` + by + `","user_name":"Synthetic",` +
		`"mediaURLs":["https://pbs.twimg.com/media/notice.jpg"],"retweet":{"tweetID":"` + original + `","text":"notice","date_epoch":1792537200,` +
		`"user_screen_name":"` + author + `","user_name":"Agency","mediaURLs":["https://pbs.twimg.com/media/notice.jpg"],` +
		`"media_extended":[{"type":"image","url":"https://pbs.twimg.com/media/notice.jpg"}],"tweetURL":"https://twitter.com/` + author + `/status/` + original + `"}}`
}

// A detail answer that is the account's repost is never a post: it is
// recorded as a repost with its own status ID, drops a pending ID at once
// with its own code and fails nothing, and an operator's refresh of it is
// done.
func TestDetailRepostIsRecordedNotStored(t *testing.T) {
	const own, retweet, original, foreign = "1900000000000000600", "1900000000000000601", "1900000000000000001", "1900000000000000602"
	rt := fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.URL.Host == profileHost:
			return response(200, `<a href="/kano/status/`+own+`">own</a>`), nil
		case strings.HasSuffix(r.URL.Path, "/"+own):
			return response(200, `{"tweetID":"`+own+`","text":"own","date_epoch":1792540800,"user_screen_name":"kano"}`), nil
		case strings.HasSuffix(r.URL.Path, "/"+retweet):
			return response(200, retweetAnswer(retweet, "Kano", original, "agency_synthetic")), nil
		default:
			// Another account's repost is that account's status.
			return response(200, retweetAnswer(foreign, "someone", original, "agency_synthetic")), nil
		}
	})
	opts := Options{Chain: []string{DiscoveryProfile}, DiscoveryLimit: 10, MaxDetailRequests: 5, PendingIDs: []string{retweet, foreign},
		PendingRetries: map[string]PendingRetry{retweet: {Failures: 1}}}
	a := NewAdapter(NewClient(&http.Client{Transport: rt}), opts)
	got, err := a.FetchRecent(context.Background(), "kano", opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Posts) != 1 || got.Posts[0].ID != own || len(got.Errors) != 0 || len(got.PendingIDs) != 0 || len(got.PendingRetries) != 0 {
		t.Fatalf("posts=%+v errors=%v pending=%v retries=%v", got.Posts, got.Errors, got.PendingIDs, got.PendingRetries)
	}
	dropped := map[string]string{}
	for _, d := range got.Dropped {
		dropped[d.ID] = d.Code
	}
	if len(dropped) != 2 || dropped[retweet] != DroppedRepost || dropped[foreign] != DroppedForeign {
		t.Fatalf("dropped=%+v", got.Dropped)
	}
	if len(got.Reposts) != 1 {
		t.Fatalf("reposts=%+v", got.Reposts)
	}
	r := got.Reposts[0]
	if r.ID != original || r.RetweetID != retweet || r.Author != "agency_synthetic" || r.Status == nil || r.Status.Text != "notice" ||
		strings.Join(r.Status.MediaURLs, ",") != "https://pbs.twimg.com/media/notice.jpg" || r.Status.URL != "https://x.com/agency_synthetic/status/"+original {
		t.Fatalf("repost=%+v status=%+v", r, r.Status)
	}

	// An operator's refresh of a stored retweet answers the same way: the
	// refresh is done and the run fails nothing, with no post to write.
	refresh := Options{RefreshOnly: true, RefreshIDs: []string{retweet}, MaxDetailRequests: 5}
	got, err = a.FetchRecent(context.Background(), "kano", refresh)
	if err != nil || len(got.Posts) != 0 || len(got.Errors) != 0 || strings.Join(got.Refreshed, ",") != retweet || len(got.Reposts) != 1 || got.Reposts[0].RetweetID != retweet {
		t.Fatalf("refresh=%+v err=%v", got, err)
	}
}

func TestDetailRepostRequiresTheRequestedIdentity(t *testing.T) {
	const requested, other, original = "1900000000000000901", "1900000000000000902", "1900000000000000903"
	for _, key := range []string{"tweetID", "tweetId", "id"} {
		for _, returned := range []string{requested, other, ""} {
			t.Run(key+"/"+returned, func(t *testing.T) {
				var payload map[string]any
				if err := json.Unmarshal([]byte(retweetAnswer(requested, "kano", original, "someone")), &payload); err != nil {
					t.Fatal(err)
				}
				delete(payload, "tweetID")
				if returned != "" {
					payload[key] = returned
				}
				body, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				client := NewClient(&http.Client{Transport: fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
					return response(200, string(body)), nil
				})})
				opts := Options{RefreshOnly: true, RefreshIDs: []string{requested}, MaxDetailRequests: 1}
				got, err := NewAdapter(client, opts).FetchRecent(context.Background(), "kano", opts)
				if returned == requested {
					if err != nil || len(got.Reposts) != 1 || got.Reposts[0].RetweetID != requested {
						t.Fatalf("matching repost: %+v err=%v", got, err)
					}
					return
				}
				if err == nil || safeCode(err) != string(ErrInvalidResponse) || len(got.Reposts) != 0 || len(got.Dropped) != 0 || len(got.Posts) != 0 {
					t.Fatalf("unverified identity must not write or remove a post: %+v err=%v", got, err)
				}
			})
		}
	}
}

func TestAPIRepostsKeepEveryRetweetIdentity(t *testing.T) {
	const original, first, second = "1900000000000000900", "1900000000000000901", "1900000000000000902"
	entry := func(id string) any {
		return map[string]any{"id": id, "referenced_tweets": []any{map[string]any{"type": "retweeted", "id": original}}}
	}
	got := APIReposts(map[string]any{"data": []any{entry(first), entry(second), entry(first)}}, "kano")
	if len(got) != 2 || got[0].RetweetID != first || got[1].RetweetID != second || got[0].ID != original || got[1].ID != original {
		t.Fatalf("distinct retweets of one original: %+v", got)
	}
}

// The account's repost whose reposted status cannot be read (no ID, or the
// requested ID itself) fails as an invalid answer and is never a post.
func TestUnreadableDetailRepostIsNeverAPost(t *testing.T) {
	const requested = "1900000000000000910"
	for name, retweet := range map[string]string{
		"no id":   `{"text":"notice","user_screen_name":"someone"}`,
		"same id": `{"tweetID":"` + requested + `","text":"notice","user_screen_name":"someone"}`,
	} {
		t.Run(name, func(t *testing.T) {
			body := `{"tweetID":"` + requested + `","text":"RT @someone: notice","date_epoch":1792540800,"user_screen_name":"kano","retweet":` + retweet + `}`
			client := NewClient(&http.Client{Transport: fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
				return response(200, body), nil
			})})
			opts := Options{RefreshOnly: true, RefreshIDs: []string{requested}, MaxDetailRequests: 1}
			got, err := NewAdapter(client, opts).FetchRecent(context.Background(), "kano", opts)
			if err == nil || safeCode(err) != string(ErrInvalidResponse) || len(got.Posts) != 0 || len(got.Reposts) != 0 {
				t.Fatalf("unreadable repost: %+v err=%v", got, err)
			}
		})
	}
}

// TestTimelineDatesRepostsByTheirPlace checks that a timeline repost, which
// names no time of its own, takes the time of the own status listed above
// it, else the later of the one below and the reposted status's own time;
// the newest page's top, and a pinned status out of order, leave it undated.
func TestTimelineDatesRepostsByTheirPlace(t *testing.T) {
	at := time.Date(2026, 10, 20, 3, 0, 0, 0, time.UTC)
	own := func(id string, hours int) map[string]any {
		return statusFixture{id: id, text: "own " + id, at: at.Add(time.Duration(-hours) * time.Hour)}.timeline()
	}
	repost := func(id string, hours int) map[string]any {
		status := statusFixture{id: id, text: "reposted " + id, at: at.Add(time.Duration(-hours) * time.Hour), author: "agency_synthetic"}.timeline()
		status["reposted_by"] = map[string]any{"screen_name": "Kano"}
		return status
	}
	dates := func(newest bool, statuses ...map[string]any) map[string]string {
		t.Helper()
		page, err := parseTimelinePage([]byte(fxPage(t, "next", statuses...)), "kano", newest)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, r := range page.Reposts {
			out[r.ID] = ""
			if r.RepostedAt != "" {
				parsed, err := time.Parse(time.RFC3339Nano, r.RepostedAt)
				if err != nil {
					t.Fatalf("repost %s: %q", r.ID, r.RepostedAt)
				}
				out[r.ID] = parsed.Sub(at).String()
			}
		}
		return out
	}
	// Between own statuses, a repost takes the time of the one above.
	got := dates(true,
		own("1900000000000000600", 0),
		repost("1900000000000000601", 5),
		own("1900000000000000602", 2),
		repost("1900000000000000603", 3),
		own("1900000000000000604", 4))
	if got["1900000000000000601"] != "0s" || got["1900000000000000603"] != "-2h0m0s" {
		t.Fatalf("between own statuses: %v", got)
	}
	// The newest page's top stays undated, for its first sighting; a later
	// page's top takes the later of the status below and its own time.
	top := []map[string]any{repost("1900000000000000611", 1), own("1900000000000000612", 2)}
	if got = dates(true, top...); got["1900000000000000611"] != "" {
		t.Fatalf("newest page top: %v", got)
	}
	if got = dates(false, top...); got["1900000000000000611"] != "-1h0m0s" {
		t.Fatalf("later page top: %v", got)
	}
	// A pinned own status older than what follows dates nothing above it.
	pinned := []map[string]any{own("1900000000000000620", 100), repost("1900000000000000621", 1), own("1900000000000000622", 2)}
	if got = dates(true, pinned...); got["1900000000000000621"] != "" {
		t.Fatalf("under a pinned status: %v", got)
	}
	if got = dates(false, pinned...); got["1900000000000000621"] != "-1h0m0s" {
		t.Fatalf("under a pinned status on a later page: %v", got)
	}
}

// feedAnswer is a vxtwitter profile answer with its newest statuses
// (with_tweets) for the account, listing items in order.
func feedAnswer(t *testing.T, account string, items ...map[string]any) string {
	t.Helper()
	list := []any{}
	for _, item := range items {
		list = append(list, item)
	}
	return string(decoded(t, map[string]any{"screen_name": account, "name": "Synthetic", "protected": false, "latest_tweets": list}))
}

// feedRetweet is the account's repost of original as the feed lists it: its
// own ID and time, and the reposted status only as a retweetURL.
func feedRetweet(by, own, original string, at time.Time) map[string]any {
	return map[string]any{"tweetID": own, "date": at.Format("Mon Jan 02 15:04:05 +0000 2006"), "date_epoch": at.Unix(),
		"user_screen_name": by, "text": "RT @agency_synthetic: notice", "retweetURL": "https://twitter.com/i/status/" + original,
		"qrtURL": nil, "likes": 3, "retweets": 1}
}

// TestFeedRepostsReadTheAccountsRetweets checks that the feed names each of
// the account's reposts by the reposted status, with the repost's own ID and
// time, and leaves out everything else it lists.
func TestFeedRepostsReadTheAccountsRetweets(t *testing.T) {
	at := time.Date(2026, 11, 28, 11, 4, 3, 0, time.UTC)
	const original, again, other, carried = "1900000000000000001", "1900000000000000002", "1900000000000000003", "1900000000000000004"
	undated := feedRetweet("kano", "1900000000000000703", again, at)
	delete(undated, "date_epoch")
	// A repost that names its author in user and carries the reposted status
	// under retweet, as a detail answer does, without a retweetURL.
	underRetweet := feedRetweet("kano", "1900000000000000705", carried, at)
	delete(underRetweet, "user_screen_name")
	underRetweet["user"] = map[string]any{"screen_name": "Kano"}
	underRetweet["retweetURL"] = nil
	underRetweet["retweet"] = statusFixture{id: carried, text: "carried", at: at.Add(-time.Hour), author: "agency_synthetic"}.detail()
	body := feedAnswer(t, "Kano",
		statusFixture{id: "1900000000000000700", text: "own", at: at}.detail(),
		feedRetweet("Kano", "1900000000000000701", original, at),
		// The same status reposted again: the newer repost counts.
		feedRetweet("kano", "1900000000000000690", original, at.Add(-time.Hour)),
		undated,
		underRetweet,
		feedRetweet("someone", "1900000000000000704", other, at),
		map[string]any{"tweetID": "1900000000000000706", "user_screen_name": "kano", "retweetURL": "https://twitter.com/i/status/1900000000000000706"})
	got, err := feedReposts([]byte(body), "kano")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("reposts=%+v", got)
	}
	if r := got[carried]; r.ID != carried || r.RetweetID != "1900000000000000705" || r.RepostedAt != "2026-11-28T11:04:03Z" {
		t.Fatalf("repost under retweet=%+v", r)
	}
	if r := got[original]; r.ID != original || r.RetweetID != "1900000000000000701" || r.RepostedAt != "2026-11-28T11:04:03Z" {
		t.Fatalf("repost=%+v", r)
	}
	// Without date_epoch the repost takes its own ID's Snowflake time.
	if r := got[again]; r.RetweetID != "1900000000000000703" || r.RepostedAt != SnowflakeTime("1900000000000000703") {
		t.Fatalf("undated repost=%+v", r)
	}
	// A protected account's empty list is no failure.
	if got, err = feedReposts([]byte(feedAnswer(t, "kano")), "kano"); err != nil || len(got) != 0 {
		t.Fatalf("empty feed=%+v err=%v", got, err)
	}
	for name, tc := range map[string]struct {
		body string
		code ErrorCode
	}{
		"not json":         {"<html>", ErrInvalidJSON},
		"another account":  {feedAnswer(t, "someone", feedRetweet("kano", "1900000000000000701", original, at)), ErrInvalidResponse},
		"without statuses": {`{"screen_name":"kano","name":"Synthetic"}`, ErrInvalidResponse},
	} {
		if _, err = feedReposts([]byte(tc.body), "kano"); safeCode(err) != string(tc.code) {
			t.Fatalf("%s: err=%v", name, err)
		}
	}
}

// TestTimelineRepostsTakeTheirOwnIDFromTheFeed checks that a run reading the
// FxTwitter timeline, whose reposts name neither their own ID nor their time,
// reads the vxtwitter feed once for them and reports the read; that a repost
// the store settled, or a run without the feed, makes no feed request; that
// a read without the repost still counts as read; and that a failed feed
// read fails nothing.
func TestTimelineRepostsTakeTheirOwnIDFromTheFeed(t *testing.T) {
	at := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	const original, retweet = "1900000000000000001", "1900000000000000801"
	repost := statusFixture{id: original, text: "notice", at: at.Add(-2 * time.Hour), author: "agency_synthetic"}.timeline()
	repost["reposted_by"] = map[string]any{"screen_name": "Kano"}
	// The repost heads the newest page, where the timeline leaves it undated.
	page := fxPage(t, "", repost, statusFixture{id: "1900000000000000800", text: "own", at: at.Add(-time.Hour)}.timeline(),
		statusFixture{id: "1900000000000000799", text: "older", at: at.Add(-3 * time.Hour)}.timeline())
	feedStatus, feedRequests, feedLists := 200, 0, true
	rt := fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.URL.Host == timelineHost:
			return response(200, page), nil
		case r.URL.Host == detailHost && r.URL.Path == "/kano":
			feedRequests++
			if _, ok := r.URL.Query()["with_tweets"]; !ok {
				t.Errorf("feed query=%q", r.URL.RawQuery)
			}
			if feedStatus != 200 {
				return response(feedStatus, "{}"), nil
			}
			if !feedLists {
				return response(200, feedAnswer(t, "kano", statusFixture{id: "1900000000000000802", text: "newer", at: at}.detail())), nil
			}
			return response(200, feedAnswer(t, "kano", feedRetweet("kano", retweet, original, at.Add(-30*time.Minute)))), nil
		}
		t.Errorf("unexpected request %s", r.URL)
		return response(404, ""), nil
	})
	fetch := func(opts Options) Result {
		t.Helper()
		opts.Chain, opts.DiscoveryLimit = []string{DiscoveryTimeline}, 10
		got, err := NewAdapter(NewClient(&http.Client{Transport: rt}), opts).FetchRecent(context.Background(), "kano", opts)
		if err != nil || len(got.Reposts) != 1 || len(got.Errors) != 0 {
			t.Fatalf("result=%+v err=%v", got, err)
		}
		return got
	}

	got := fetch(Options{RepostFeed: true})
	if r := got.Reposts[0]; feedRequests != 1 || r.ID != original || r.RetweetID != retweet || r.RepostedAt != "2026-11-28T11:30:00Z" ||
		r.Status == nil || r.Status.Text != "notice" || got.RepostsDated != 1 || got.RepostFeedError != "" || !got.RepostFeedRead {
		t.Fatalf("requests=%d repost=%+v result=%+v", feedRequests, r, got)
	}
	// The repost's own ID is the account's newest status, so it moves the
	// cursor.
	if got.NextCursor != retweet {
		t.Fatalf("cursor=%s", got.NextCursor)
	}

	// A settled repost, or a run without the feed, stays as the timeline
	// lists it and makes no feed request.
	for _, opts := range []Options{{RepostFeed: true, SettledReposts: map[string]bool{original: true}}, {}} {
		got = fetch(opts)
		if r := got.Reposts[0]; feedRequests != 1 || r.RetweetID != "" || r.RepostedAt != "" || got.RepostsDated != 0 || got.RepostFeedRead {
			t.Fatalf("requests=%d repost=%+v", feedRequests, r)
		}
	}

	// A feed that does not list the repost is still a read, which the store
	// records so that the repost is not read for again.
	feedLists = false
	got = fetch(Options{RepostFeed: true})
	if r := got.Reposts[0]; feedRequests != 2 || r.RetweetID != "" || got.RepostsDated != 0 || got.RepostFeedError != "" || !got.RepostFeedRead {
		t.Fatalf("requests=%d repost=%+v result=%+v", feedRequests, r, got)
	}

	// A failed feed read records its code, fails nothing and leaves the
	// repost as the timeline lists it.
	feedStatus = 503
	got = fetch(Options{RepostFeed: true})
	if r := got.Reposts[0]; feedRequests != 3 || r.RetweetID != "" || r.RepostedAt != "" || got.RepostFeedError != string(ErrServer) || got.RepostFeedRead {
		t.Fatalf("requests=%d repost=%+v result=%+v", feedRequests, r, got)
	}
}
