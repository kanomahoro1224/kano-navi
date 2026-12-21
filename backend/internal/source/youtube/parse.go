package youtube

import (
	"encoding/json"
	"encoding/xml"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Video struct {
	ID, Title, PublishedAt, ScheduledAt, URL, ThumbnailURL, Kind string
	// ScheduledOn is a start known only to the day (YYYY-MM-DD), as yt-dlp's
	// release_date names it, while ScheduledAt is empty. It carries no time:
	// the store writes it as a date-only entry.
	ScheduledOn string
	// EndedAt is the broadcast end a watch page reports once a stream or
	// premiere finishes; it stays empty while unknown.
	EndedAt    string
	IsUpcoming bool
	// LiveNow is the watch page's own live signal: the player's isLive or the
	// broadcast details' isLiveNow, without a reported end.
	LiveNow bool
	// LiveStatus classifies a checked broadcast as LiveUpcoming, LiveNow or
	// LiveEnded. It stays empty for an ordinary video and for pages that do not
	// say, such as a feed entry that was never checked.
	LiveStatus string
	// Premiere marks a scheduled upload that is not live content.
	// PremiereKnown says whether a check could tell: a watch page naming
	// isLiveContent false, or true once the broadcast is over, a Data API
	// answer with a length for an upcoming or live broadcast, or one for an
	// ended broadcast that the channel's live or long-form playlist names.
	// The store keeps a known verdict for any other API answer of an ended
	// broadcast, which cannot tell.
	Premiere, PremiereKnown bool
	// Unclassified marks a Data API answer for an ended broadcast that no
	// check could call a premiere or a stream, used only when its watch page
	// fails. It updates the title, thumbnail, times and length; the stored
	// kind, event type and premiere verdict stay.
	Unclassified bool
	FeedOnly     bool
	// DurationSeconds is the player's length; zero while unknown, as for a
	// feed entry, a waiting room or a broadcast still on air.
	DurationSeconds int
	// Short is the feed's format signal: true for an entry YouTube links to
	// its /shorts/ page, false for one it links to a watch page, and nil while
	// unknown, as for a watch-page read or an entry naming neither.
	Short *bool
	// Availability is who can watch the video (AvailabilityPublic and the
	// rest) as a check could tell, or empty while unknown.
	Availability string
	// MembersUnknown marks an Availability that cannot tell a members-only
	// video from a public one, as a Data API answer's public or unlisted:
	// the store keeps a stored members verdict over it.
	MembersUnknown bool
	// ChannelID is the uploading channel as a detail check reports it, or
	// empty while unknown; only an operator's single read compares it.
	ChannelID string
}

// Broadcast states a watch page can report.
const (
	LiveStatusUpcoming = "upcoming"
	LiveStatusLive     = "live"
	LiveStatusEnded    = "ended"
)

// Video forms, the stored kind. Only platform facts decide one: a detail
// check's broadcast start and premiere verdict. A listing alone cannot tell,
// so its entries are KindUnknown until a check reads them. What a video is
// about is its content tag, never its kind.
const (
	KindStream   = "stream"
	KindPremiere = "premiere"
	KindUpload   = "upload"
	KindUnknown  = "unknown"
)

// formOf names the form a detail check reports.
func formOf(v Video) string {
	switch {
	case v.ScheduledAt == "":
		return KindUpload
	case v.Premiere:
		return KindPremiere
	default:
		return KindStream
	}
}

type feedLink struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
}

// feedShort reads an entry's alternate link. YouTube links a Short to its
// /shorts/ page and every other upload, stream or premiere to its watch page;
// any other link, or none, leaves the format unknown rather than guessed.
func feedShort(id string, links []feedLink) *bool {
	for _, link := range links {
		// Atom's default relation is alternate.
		if rel := strings.TrimSpace(link.Rel); rel != "" && rel != "alternate" {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(link.Href))
		if err != nil || u.Scheme != "https" || u.Host != "www.youtube.com" && u.Host != "youtube.com" {
			continue
		}
		short := u.Path == "/shorts/"+id
		if short || u.Path == "/watch" && u.Query().Get("v") == id {
			return &short
		}
	}
	return nil
}

func ParseFeed(body []byte) ([]Video, error) {
	var feed struct {
		XMLName xml.Name `xml:"feed"`
		Entries []struct {
			ID        string     `xml:"videoId"`
			Title     string     `xml:"title"`
			Published string     `xml:"published"`
			Links     []feedLink `xml:"link"`
			Group     struct {
				Thumbnail struct {
					URL string `xml:"url,attr"`
				} `xml:"thumbnail"`
			} `xml:"group"`
		} `xml:"entry"`
	}
	if xml.Unmarshal(body, &feed) != nil || len(feed.Entries) == 0 {
		return nil, &Error{"youtube_invalid_feed"}
	}
	out := []Video{}
	seen := map[string]bool{}
	for _, entry := range feed.Entries {
		t, err := time.Parse(time.RFC3339Nano, entry.Published)
		if !videoID.MatchString(entry.ID) || err != nil || seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true
		title := html.UnescapeString(strings.TrimSpace(entry.Title))
		if title == "" {
			title = "YouTube 更新"
		}
		thumbnail := entry.Group.Thumbnail.URL
		if thumbnail == "" {
			thumbnail = "https://i.ytimg.com/vi/" + entry.ID + "/hqdefault.jpg"
		}
		out = append(out, Video{ID: entry.ID, Title: title, PublishedAt: t.UTC().Format(time.RFC3339Nano), URL: "https://www.youtube.com/watch?v=" + entry.ID, ThumbnailURL: thumbnail, Kind: KindUnknown, Short: feedShort(entry.ID, entry.Links)})
		if len(out) == 50 {
			break
		}
	}
	if len(out) == 0 {
		return nil, &Error{"youtube_invalid_feed"}
	}
	return out, nil
}

var idsPattern = regexp.MustCompile(`(?:watch\?v=|videoId["']?\s*[:=]\s*["']|/live/)([A-Za-z0-9_-]{11})`)

func DiscoverIDs(body []byte) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, m := range idsPattern.FindAllStringSubmatch(strings.ReplaceAll(string(body), `\u002F`, "/"), -1) {
		if !seen[m[1]] {
			out = append(out, m[1])
			seen[m[1]] = true
			if len(out) == 200 {
				break
			}
		}
	}
	return out
}

var playerPattern = regexp.MustCompile(`\bytInitialPlayerResponse(?:["']\])?\s*[:=]\s*\{`)
var encodedPlayerPattern = regexp.MustCompile(`"player_response"\s*:\s*("(?:\\.|[^"\\])*")`)

type playerResponse struct {
	VideoDetails struct {
		VideoID     string `json:"videoId"`
		ChannelID   string `json:"channelId"`
		Title       string `json:"title"`
		Upcoming    bool   `json:"isUpcoming"`
		LiveContent *bool  `json:"isLiveContent"`
		Live        bool   `json:"isLive"`
		// Length is a decimal string; "0" while a broadcast is on air.
		Length string `json:"lengthSeconds"`
	} `json:"videoDetails"`
	Playability struct {
		Status string `json:"status"`
		// Reason and Messages say why a page is not playable; the error
		// screen's subreason may add to them.
		Reason      string   `json:"reason"`
		Messages    []string `json:"messages"`
		ErrorScreen struct {
			Renderer struct {
				Reason    playerText `json:"reason"`
				Subreason playerText `json:"subreason"`
			} `json:"playerErrorMessageRenderer"`
			Interstitial struct {
				Content struct {
					View struct {
						Title       struct{ Content string } `json:"title"`
						Description struct{ Content string } `json:"description"`
					} `json:"interstitialViewModel"`
				} `json:"content"`
			} `json:"playerInterstitialRenderer"`
		} `json:"errorScreen"`
	} `json:"playabilityStatus"`
	Microformat struct {
		Renderer struct {
			Broadcast *broadcastDetails `json:"liveBroadcastDetails"`
			// PublishDate is an RFC 3339 instant, or a bare date on older pages.
			PublishDate string `json:"publishDate"`
			Unlisted    bool   `json:"isUnlisted"`
		} `json:"playerMicroformatRenderer"`
	} `json:"microformat"`
}

// playerText is a player string, given whole or in runs.
type playerText struct {
	SimpleText string `json:"simpleText"`
	Runs       []struct {
		Text string `json:"text"`
	} `json:"runs"`
}

func (t playerText) String() string {
	out := t.SimpleText
	for _, run := range t.Runs {
		out += run.Text
	}
	return out
}

type broadcastDetails struct {
	LiveNow *bool  `json:"isLiveNow"`
	Start   string `json:"startTimestamp"`
	End     string `json:"endTimestamp"`
}

// CodeLoginRequired is what ParseWatch reports for YouTube's bot check, which
// covers every watch page of a host at once: a LOGIN_REQUIRED player whose
// reason names the check ("Sign in to confirm you're not a bot"), or the
// check's page without a player. A LOGIN_REQUIRED reason that names another
// cause of a single video is not the check: a private video reports
// CodePrivate and an age gate is incomplete. A missing or unrecognized reason
// counts as the bot check, since that is how the check reaches the server; at
// worst it ends one run's page requests early. Members-only videos answer
// UNPLAYABLE: one without a start time reports CodeMembers. The reasons are
// read in English and Japanese.
const CodeLoginRequired = "youtube_watch_login_required"

// CodePrivate is what ParseWatch reports for a private video: the page of
// that one video asks to sign in, and no later page will say more.
const CodePrivate = "youtube_watch_private"

// CodeMembers is what ParseWatch reports for a members-only video whose page
// has too little to read without a membership.
const CodeMembers = "youtube_watch_members"

var botCheckPattern = regexp.MustCompile(`(?i)confirm you(?:'|’|&#39;|&#x27;|\\u0027|\\u2019)re not a bot|ボットではないことを確認`)

// privatePattern names a private video, ageGatePattern an age gate and
// membersPattern a members-only video. All are reasons of one video, not the
// host.
var (
	privatePattern = regexp.MustCompile(`(?i)private video|video is private|非公開`)
	ageGatePattern = regexp.MustCompile(`(?i)confirm your age|age[- ]restricted|inappropriate for some users|年齢`)
	membersPattern = regexp.MustCompile(`(?i)members[- ]only|join this channel|メンバー限定|メンバーになる|メンバーシップ`)
)

// playabilityReason joins every text an unplayable player gives for itself.
func playabilityReason(player playerResponse) string {
	p := player.Playability
	view := p.ErrorScreen.Interstitial.Content.View
	return strings.Join(append([]string{p.Reason, p.ErrorScreen.Renderer.Reason.String(), p.ErrorScreen.Renderer.Subreason.String(), view.Title.Content, view.Description.Content}, p.Messages...), "\n")
}

// Who can watch a video (Video.Availability). Empty is unknown.
const (
	AvailabilityPublic   = "public"
	AvailabilityUnlisted = "unlisted"
	AvailabilityMembers  = "members"
	AvailabilityPrivate  = "private"
	AvailabilityRemoved  = "removed"
)

// watchAvailability reads who can watch a video from a page that passed the
// completeness checks: a playable page or a waiting room of this video is
// public or unlisted, a members-only one (a stream archive or waiting room
// still names its start) members, any other unknown.
func watchAvailability(player playerResponse, found bool) string {
	status := player.Playability.Status
	switch {
	case !found:
		return ""
	case (status == "UNPLAYABLE" || status == "LIVE_STREAM_OFFLINE") && membersPattern.MatchString(playabilityReason(player)):
		return AvailabilityMembers
	case (status == "OK" || status == "LIVE_STREAM_OFFLINE") && player.Microformat.Renderer.Unlisted:
		return AvailabilityUnlisted
	case status == "OK" || status == "LIVE_STREAM_OFFLINE":
		return AvailabilityPublic
	}
	return ""
}

// errBotCheck is the failure of a page that names YouTube's bot check
// itself. A sign-in page with an unrecognized reason is another *Error with the
// same code, which FailedAvailability may read as a private video.
var errBotCheck = &Error{CodeLoginRequired}

// FailedAvailability is who can watch a video whose watch page failed with
// err, or "" when the failure tells nothing. absent says that a Data API call
// that succeeded left the video out, as it does private and removed videos:
// then a page that asks to sign in for a reason other than the bot check is
// private, and another answered page without the details is removed. A page
// that was not answered at all (a timeout, a 5xx) never tells.
func FailedAvailability(err error, absent bool) string {
	code := safeError(err)
	switch {
	case err == nil || err == errBotCheck:
		return ""
	case code == CodePrivate:
		return AvailabilityPrivate
	case code == CodeMembers:
		return AvailabilityMembers
	case absent && code == CodeLoginRequired:
		return AvailabilityPrivate
	case absent && strings.HasPrefix(code, "youtube_watch_"):
		return AvailabilityRemoved
	}
	return ""
}

// ParseWatch reads one watch page. A page that does not pass the
// completeness checks reports youtube_watch_details_incomplete, CodeMembers
// for a members-only video, or CodeLoginRequired or CodePrivate when it asks
// to sign in.
func ParseWatch(body []byte, id string) (Video, error) {
	text := string(body)
	v := Video{ID: id, URL: "https://www.youtube.com/watch?v=" + id}
	var player playerResponse
	found := false
	if m := playerPattern.FindStringIndex(text); m != nil {
		// Decode exactly the balanced JSON object; braces and escapes in strings
		// are handled by encoding/json, not an HTML-wide regular expression.
		if json.NewDecoder(strings.NewReader(text[m[1]-1:])).Decode(&player) != nil {
			return v, &Error{"youtube_watch_details_incomplete"}
		}
		found = true
	} else if m := encodedPlayerPattern.FindStringSubmatch(text); m != nil {
		var decoded string
		if json.Unmarshal([]byte(m[1]), &decoded) != nil || json.Unmarshal([]byte(decoded), &player) != nil {
			return v, &Error{"youtube_watch_details_incomplete"}
		}
		found = true
	}
	if found && player.VideoDetails.VideoID != "" && player.VideoDetails.VideoID != id {
		return v, &Error{"youtube_watch_details_incomplete"}
	}
	v.Title = strings.TrimSpace(player.VideoDetails.Title)
	v.ChannelID = player.VideoDetails.ChannelID
	if v.Title == "" {
		v.Title = meta(text, "og:title")
	}
	if v.Title == "" {
		v.Title = meta(text, "twitter:title")
	}
	raw := jsonField(text, "scheduledStartTime")
	if raw == "" {
		raw = jsonField(text, "startTimestamp")
	}
	if raw != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			if n, e := strconv.ParseInt(raw, 10, 64); e == nil && n > 0 {
				if n < 1e12 {
					n *= 1000
				}
				t = time.UnixMilli(n)
				err = nil
			}
		}
		if err != nil {
			return v, &Error{"youtube_watch_details_incomplete"}
		}
		v.ScheduledAt = t.UTC().Format(time.RFC3339Nano)
	}
	v.IsUpcoming = player.VideoDetails.Upcoming || (!found && regexp.MustCompile(`"isUpcoming"\s*:\s*true`).MatchString(text))
	if v.Title == "" || (v.IsUpcoming && v.ScheduledAt == "") || (v.ScheduledAt == "" && (!found || player.VideoDetails.VideoID != id || player.Playability.Status != "OK")) {
		if !found {
			if botCheckPattern.MatchString(text) {
				return v, errBotCheck
			}
			return v, &Error{"youtube_watch_details_incomplete"}
		}
		reason := playabilityReason(player)
		switch player.Playability.Status {
		case "LOGIN_REQUIRED":
			switch {
			case botCheckPattern.MatchString(reason):
				return v, errBotCheck
			case privatePattern.MatchString(reason):
				return v, &Error{CodePrivate}
			case !ageGatePattern.MatchString(reason):
				return v, &Error{CodeLoginRequired}
			}
		case "UNPLAYABLE":
			if membersPattern.MatchString(reason) {
				return v, &Error{CodeMembers}
			}
		}
		return v, &Error{"youtube_watch_details_incomplete"}
	}
	// The end is optional detail read only from the flat broadcast object; an
	// unreadable one leaves it unknown.
	if i := strings.Index(text, `"liveBroadcastDetails"`); i >= 0 && v.ScheduledAt != "" {
		details := text[i:]
		if j := strings.IndexByte(details, '}'); j >= 0 {
			details = details[:j]
		}
		if t, err := time.Parse(time.RFC3339Nano, jsonField(details, "endTimestamp")); err == nil {
			v.EndedAt = t.UTC().Format(time.RFC3339Nano)
		}
	}
	liveState(&v, player, found)
	v.Availability = watchAvailability(player, found)
	// isLiveContent: false always means a premiere. Before the broadcast ends
	// a premiere can read as live content too, so a stream verdict waits for
	// a page that reports it over.
	if live := player.VideoDetails.LiveContent; found && v.ScheduledAt != "" && live != nil {
		v.Premiere = !*live
		v.PremiereKnown = v.Premiere || v.LiveStatus == LiveStatusEnded
	}
	if n, err := strconv.Atoi(player.VideoDetails.Length); err == nil && n > 0 && !v.IsUpcoming && !v.LiveNow {
		v.DurationSeconds = n
	}
	v.ThumbnailURL = meta(text, "og:image")
	v.PublishedAt = utcTime(player.Microformat.Renderer.PublishDate)
	if t, err := time.Parse("2006-01-02", player.Microformat.Renderer.PublishDate); err == nil {
		v.PublishedAt = t.Format(time.RFC3339Nano)
	}
	return v, nil
}

// liveState reads the broadcast signals of a page that already passed the
// completeness checks. An unreadable signal leaves the state unknown rather
// than guessing it from the start time.
func liveState(v *Video, player playerResponse, found bool) {
	details := player.Microformat.Renderer.Broadcast
	if !found || details == nil {
		if v.IsUpcoming {
			v.LiveStatus = LiveStatusUpcoming
		}
		return
	}
	if t, err := time.Parse(time.RFC3339Nano, details.End); err == nil {
		v.EndedAt = t.UTC().Format(time.RFC3339Nano)
	}
	now := player.VideoDetails.Live || details.LiveNow != nil && *details.LiveNow
	switch {
	case v.IsUpcoming:
		v.LiveStatus = LiveStatusUpcoming
		return
	case now && v.EndedAt == "":
		v.LiveNow, v.LiveStatus = true, LiveStatusLive
	case v.EndedAt != "" || details.LiveNow != nil:
		// The player answered isLiveNow: false for a broadcast that is
		// neither upcoming nor live, so it is over even without an end time.
		v.LiveStatus = LiveStatusEnded
	default:
		return
	}
	// A started broadcast reports its actual start, which replaces the
	// reservation time.
	if t, err := time.Parse(time.RFC3339Nano, details.Start); err == nil {
		v.ScheduledAt = t.UTC().Format(time.RFC3339Nano)
	}
}
func jsonField(text, field string) string {
	m := regexp.MustCompile(`"` + regexp.QuoteMeta(field) + `"\s*:\s*("(?:\\.|[^"\\])*")`).FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	var value string
	_ = json.Unmarshal([]byte(m[1]), &value)
	return value
}
func meta(text, name string) string {
	for _, tag := range regexp.MustCompile(`(?i)<meta\b[^>]*>`).FindAllString(text, -1) {
		attrs := map[string]string{}
		for _, m := range regexp.MustCompile(`(?i)(property|name|content)\s*=\s*["']([^"']*)["']`).FindAllStringSubmatch(tag, -1) {
			attrs[strings.ToLower(m[1])] = html.UnescapeString(m[2])
		}
		if attrs["property"] == name || attrs["name"] == name {
			return attrs["content"]
		}
	}
	return ""
}
