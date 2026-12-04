package x

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Discovery sources a run can report.
const (
	DiscoveryTimeline = "timeline"
	DiscoveryProfile  = "profile"
)

// TimelineStatus is one of the account's own statuses as a timeline page lists
// it. Post is nil when the entry has no usable publication time or content;
// PublishedAt then comes from the Snowflake ID when it is a real one.
type TimelineStatus struct {
	ID, PublishedAt string
	Post            *Post
}

// TimelineStatuses is one newest-first page of the account's own statuses,
// and the account's reposts the page lists.
type TimelineStatuses struct {
	Statuses []TimelineStatus
	Reposts  []Repost
	Avatars  map[string]string
	Next     string
}

var handlePattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,30}$`)

// TimelineStatuses reads one timeline page of up to count statuses and
// normalizes each own status from the page itself, so an operator window
// needs no detail requests. Reposts are listed apart, never as statuses.
func (a *Adapter) TimelineStatuses(ctx context.Context, account, cursor string, count int) (TimelineStatuses, error) {
	account = strings.TrimPrefix(strings.TrimSpace(account), "@")
	if !handlePattern.MatchString(account) {
		return TimelineStatuses{}, &Error{Code: ErrInvalidResponse, Err: errors.New("invalid account")}
	}
	body, err := a.Client.TimelineWithReplies(ctx, account, cursor, count, true)
	if err != nil {
		return TimelineStatuses{}, err
	}
	return parseTimelinePage(body, account, cursor == "")
}

// parseTimelineStatuses reads the newest page of a timeline (see
// parseTimelinePage).
func parseTimelineStatuses(body []byte, account string) (TimelineStatuses, error) {
	return parseTimelinePage(body, account, true)
}

// parseTimelinePage reads one timeline page; newest is set for the page an
// empty cursor requests, whose top lies at the present (see
// dateTimelineReposts).
func parseTimelinePage(body []byte, account string, newest bool) (TimelineStatuses, error) {
	var payload struct {
		Code    int              `json:"code"`
		Results []map[string]any `json:"results"`
		Cursor  struct {
			Bottom string `json:"bottom"`
		} `json:"cursor"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return TimelineStatuses{}, &Error{Code: ErrInvalidJSON}
	}
	if (payload.Code != 0 && payload.Code != 200) || payload.Results == nil {
		return TimelineStatuses{}, &Error{Code: ErrInvalidResponse, Err: errors.New("timeline without results")}
	}
	page := TimelineStatuses{Statuses: []TimelineStatus{}, Reposts: []Repost{}, Avatars: map[string]string{}, Next: payload.Cursor.Bottom}
	// others holds the other authors' statuses the page lists, such as the
	// status an own reply answers, which a with-replies page lists beside it.
	others := map[string]*Quote{}
	// slots keeps the page's own statuses and reposts in page order, which
	// dates the reposts whose own time the page does not name.
	slots := []timelineSlot{}
	for _, status := range payload.Results {
		id := stringValue(status["id"])
		author := object(status["author"])
		authorAvatar := extractAuthorAvatarURL(author, status)
		recordDiscoveredAvatar(page.Avatars, stringValue(author["screen_name"]), authorAvatar)
		quotedObj := object(status["quote"])
		quotedAuthor := object(quotedObj["author"])
		quoteAvatar := extractAuthorAvatarURL(quotedAuthor, quotedObj)
		if statusIDPattern.MatchString(id) && strings.EqualFold(repostedBy(status), account) {
			if len(author) > 0 {
				status["author"] = map[string]any{"screen_name": author["screen_name"], "name": author["name"]}
			}
			if len(quotedAuthor) > 0 {
				quotedObj["author"] = map[string]any{"screen_name": quotedAuthor["screen_name"], "name": quotedAuthor["name"]}
			}
			if repost, ok := timelineRepost(status, account); ok {
				if repost.Status != nil && repost.Status.AuthorAvatarURL == "" {
					repost.Status.AuthorAvatarURL = authorAvatar
				}
				if repost.Status != nil && repost.Status.NestedQuote != nil {
					if repost.Status.NestedQuote.AuthorAvatarURL == "" {
						repost.Status.NestedQuote.AuthorAvatarURL = quoteAvatar
					}
					recordDiscoveredAvatar(page.Avatars, repost.Status.NestedQuote.AuthorHandle, repost.Status.NestedQuote.AuthorAvatarURL)
				}
				slots = append(slots, timelineSlot{repost: len(page.Reposts)})
				page.Reposts = append(page.Reposts, repost)
			}
			continue
		}
		if !statusIDPattern.MatchString(id) {
			continue
		}
		if !strings.EqualFold(stringValue(author["screen_name"]), account) {
			if other := quoteFrom(status); other != nil && !other.Unavailable && other.ID == id {
				if other.AuthorAvatarURL == "" {
					other.AuthorAvatarURL = authorAvatar
				}
				others[id] = other
			}
			continue
		}
		// Every status repeats the whole author profile; the post keeps its name.
		status["author"] = map[string]any{"screen_name": author["screen_name"], "name": author["name"]}
		if len(quotedAuthor) > 0 {
			quotedObj["author"] = map[string]any{"screen_name": quotedAuthor["screen_name"], "name": quotedAuthor["name"]}
		}
		entry := TimelineStatus{ID: id}
		if post := Normalize(status, id, account); post != nil && post.ID == id {
			post.AuthorAvatarURL = authorAvatar
			if post.Quote != nil {
				if post.Quote.AuthorAvatarURL == "" {
					post.Quote.AuthorAvatarURL = quoteAvatar
				}
				recordDiscoveredAvatar(page.Avatars, post.Quote.AuthorHandle, post.Quote.AuthorAvatarURL)
			}
			// Like the detail answer, raw_json declares the post's own images
			// for schedule extraction; a quoted status's are never among them.
			own := []any{}
			for _, u := range fxMediaURLs(object(status["media"])) {
				if u != "" {
					own = append(own, u)
				}
			}
			post.Raw["mediaURLs"] = own
			entry.Post, entry.PublishedAt = post, post.PublishedAt
		} else if len(id) >= 15 {
			entry.PublishedAt = snowflakeTime(id).Format(time.RFC3339Nano)
		}
		slots = append(slots, timelineSlot{repost: -1, at: entry.PublishedAt})
		page.Statuses = append(page.Statuses, entry)
	}
	dateTimelineReposts(page.Reposts, slots, newest)
	for _, entry := range page.Statuses {
		if entry.Post != nil && entry.Post.ReplyToStatusID != "" {
			entry.Post.ReplyParent = others[entry.Post.ReplyToStatusID]
		}
	}
	return page, nil
}

// Gap is a stretch of an account's timeline that an incremental run could not
// read within its cap: statuses newer than Floor that older pages still hold.
// Cursor is the FxTwitter continuation where reading resumes; empty restarts
// at the newest page. Older is an earlier gap below Floor, read from its own
// continuation once this one is. Ceiling is the oldest status above the gap
// that the read which opened it reached, which bounds an API read of the gap;
// a status stored inside the gap later, such as a post pinned during a burst
// or one fetched by hand, must not lower that bound. A gap stored without one
// falls back to the oldest stored status above Floor. See the source schedule
// read contract in the architecture documentation.
type Gap struct {
	Cursor  string `json:"cursor,omitempty"`
	Floor   string `json:"floor"`
	Ceiling string `json:"ceiling,omitempty"`
	Older   *Gap   `json:"older,omitempty"`
}

// gapCeiling is the oldest status of ids, listed newest first, that lies
// above floor, skipping a leading status listed out of order (a pinned post),
// or "" when none does.
func gapCeiling(ids []string, floor string) string {
	ceiling := ""
	for i, id := range ids {
		if i == 0 && len(ids) > 1 && idAfter(ids[1], id) {
			continue
		}
		if idAfter(id, floor) {
			ceiling = id
		}
	}
	return ceiling
}

// ErrTimelineGap reports a gap the timeline ended before closing, which only
// a date window through the API can still fill.
const ErrTimelineGap ErrorCode = "x_timeline_gap"

// maxGaps bounds the gaps an account keeps.
const maxGaps = 4

// withGap puts a newly opened gap ahead of the earlier ones, which keep their
// continuations, so a burst that opens gap after gap does not undo what was
// read of an older one. Earlier gaps not below the new floor are covered by
// it. Past maxGaps the oldest ones merge into the last kept: reading on from
// its continuation down to the oldest floor covers them all.
func withGap(earlier *Gap, opened Gap) *Gap {
	for earlier != nil && !idAfter(opened.Floor, earlier.Floor) {
		earlier = earlier.Older
	}
	head := &opened
	tail := head
	for n := 1; earlier != nil; n++ {
		if n == maxGaps {
			for floor := earlier; floor != nil; floor = floor.Older {
				tail.Floor = floor.Floor
			}
			break
		}
		next := *earlier
		tail.Older = &next
		tail, earlier = &next, earlier.Older
	}
	tail.Older = nil
	return head
}

// discovery is what one run read from the timeline. posts holds the statuses
// a page listed with usable content, by ID; gap is the account's gap after the
// run; notes are controlled codes about it.
type discovery struct {
	ids     []string
	posts   map[string]*Post
	reposts []Repost
	avatars map[string]string
	gap     *Gap
	notes   []string
}

// timelinePage is one page's own status IDs, newest first, and continuation.
type timelinePage struct {
	IDs  []string
	Next string
}

// discoverTimeline pages the account's timeline back until a page ends at a
// stored post, the stored cursor or the bootstrap cutoff. It takes at most
// DiscoveryLimit statuses that are not stored, in as many pages of 20 (at most
// 10). A head that stops short of the stored cursor opens a gap, so the cap
// never skips statuses; a head that reaches it continues an earlier gap with
// a page budget of its own. A failed first page is returned so the caller can
// fall back to the profile page; a later failure keeps the newer pages
// already read.
func (a *Adapter) discoverTimeline(ctx context.Context, account string, opts Options, cutoff time.Time) (discovery, error) {
	pages := (opts.DiscoveryLimit + TimelinePageSize - 1) / TimelinePageSize
	pages = min(max(pages, 1), maxTimelinePages)
	found := discovery{ids: []string{}, posts: map[string]*Post{}, avatars: map[string]string{}, gap: opts.Gap}
	seen := map[string]bool{}
	taken := 0
	full := func() bool { return opts.DiscoveryLimit > 0 && taken >= opts.DiscoveryLimit }
	// take adds a page's statuses while keep holds and the cap allows, and
	// returns the rest. Stored statuses are listed for refreshes but do not
	// count against the cap.
	take := func(ids []string, keep func(string) bool) []string {
		for i, id := range ids {
			if !keep(id) {
				return ids[i:]
			}
			if seen[id] {
				continue
			}
			if !opts.KnownIDs[id] {
				if full() {
					return ids[i:]
				}
				taken++
			}
			seen[id] = true
			found.ids = append(found.ids, id)
		}
		return nil
	}
	read := 0
	timeline := func(cursor string) (timelinePage, error) {
		read++
		body, err := a.Client.TimelineWithReplies(ctx, account, cursor, TimelinePageSize, !opts.ExcludeReplies)
		if err != nil {
			return timelinePage{}, err
		}
		statuses, err := parseTimelinePage(body, account, cursor == "")
		if err != nil {
			return timelinePage{}, err
		}
		// The page already carries each status, so the run stores it without
		// a detail request; one without usable content is left to the detail.
		page := timelinePage{IDs: make([]string, 0, len(statuses.Statuses)), Next: statuses.Next}
		for _, status := range statuses.Statuses {
			page.IDs = append(page.IDs, status.ID)
			if status.Post != nil {
				found.posts[status.ID] = status.Post
			}
		}
		found.reposts = append(found.reposts, statuses.Reposts...)
		for handle, avatar := range statuses.Avatars {
			recordDiscoveredAvatar(found.avatars, handle, avatar)
		}
		return page, nil
	}
	all := func(string) bool { return true }
	fresh := func(id string) bool { return !reachesStored(id, opts, cutoff) }
	cursor, resume, short := "", "", false
	for {
		page, err := timeline(cursor)
		if err != nil {
			if read == 1 {
				return found, err
			}
			resume, short = cursor, true
			break
		}
		rest := take(page.IDs, all)
		end := page.Next == "" || page.Next == cursor
		stored := len(page.IDs) > 0 && reachesStored(page.IDs[len(page.IDs)-1], opts, cutoff)
		if full() {
			switch {
			case slices.ContainsFunc(rest, fresh):
				resume, short = cursor, true
			case !stored && !end:
				resume, short = page.Next, true
			}
			break
		}
		if stored || end {
			break
		}
		cursor = page.Next
		if read >= pages {
			resume, short = cursor, true
			break
		}
	}
	// Without a cursor the bootstrap is bounded on purpose and opens no gap.
	if short {
		if opts.CursorID != "" {
			found.gap = withGap(found.gap, Gap{Cursor: resume, Floor: opts.CursorID, Ceiling: gapCeiling(found.ids, opts.CursorID)})
		}
		return found, nil
	}
	gap := found.gap
	if gap == nil {
		return found, nil
	}
	cursor, read = gap.Cursor, 0
	restarted := false
	for read < pages && !full() {
		page, err := timeline(cursor)
		if err != nil {
			if ctx.Err() != nil {
				return found, nil
			}
			// A stale continuation must not pin the gap: read it again from
			// the newest page, now or in the next run.
			if cursor != "" && !restarted {
				restarted, cursor = true, ""
				gap = &Gap{Floor: gap.Floor, Ceiling: gap.Ceiling, Older: gap.Older}
				found.gap = gap
				continue
			}
			found.notes = append(found.notes, "timeline gap: "+safeCode(err))
			return found, nil
		}
		// The newest page can lead with a pinned post out of order, so the
		// floor is reached only by a status that no status above it follows.
		last := -1
		inGap := []string{}
		for i, id := range page.IDs {
			if idAfter(id, gap.Floor) {
				last = i
				inGap = append(inGap, id)
			}
		}
		rest := take(inGap, all)
		switch {
		case len(rest) > 0:
			// The cap ends the run inside this page, so the next one reads it again.
			found.gap = &Gap{Cursor: cursor, Floor: gap.Floor, Ceiling: gap.Ceiling, Older: gap.Older}
			return found, nil
		case last < len(page.IDs)-1:
			// The floor is reached: the gap is read, and an older one goes on
			// from its own continuation.
			if gap = gap.Older; gap == nil {
				found.gap = nil
				return found, nil
			}
			found.gap, cursor, restarted = gap, gap.Cursor, false
			continue
		case page.Next == "" || page.Next == cursor:
			// Older gaps lie further back still.
			found.gap = nil
			found.notes = append(found.notes, string(ErrTimelineGap)+"; the timeline ends before the stored cursor")
			return found, nil
		}
		cursor = page.Next
		gap = &Gap{Cursor: cursor, Floor: gap.Floor, Ceiling: gap.Ceiling, Older: gap.Older}
		found.gap = gap
	}
	return found, nil
}

// reachesStored reports whether a page's oldest own status shows that older
// pages hold nothing new: it is already stored, not after the stored cursor,
// or before the bootstrap cutoff.
func reachesStored(id string, opts Options, cutoff time.Time) bool {
	if opts.KnownIDs[id] || (opts.CursorID != "" && !idAfter(id, opts.CursorID)) {
		return true
	}
	return !cutoff.IsZero() && len(id) >= 15 && snowflakeTime(id).Before(cutoff)
}

// idAfter compares decimal status IDs, which X assigns in time order.
func idAfter(a, b string) bool {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		return len(a) > len(b)
	}
	return a > b
}

// timelineSlot is one place on a timeline page: an own status's publication
// time (repost -1), or the repost at index repost of the page's reposts.
type timelineSlot struct {
	repost int
	at     string
}

// dateTimelineReposts dates the page's reposts that name no time of their
// own. A timeline lists the account's statuses and reposts newest first by
// their own IDs, so a repost was made between the own statuses listed above
// and below it, and after the status it reposts. It takes the time of the
// nearest own status above it; without one, or when that one is older than
// what lies below (a pinned status heads the newest page), it takes the
// later of the nearest own status below and the reposted status's own time,
// except on the newest page, whose top lies at the present: a repost there
// stays undated and its first sighting dates it.
func dateTimelineReposts(reposts []Repost, slots []timelineSlot, newest bool) {
	for i, slot := range slots {
		if slot.repost < 0 || reposts[slot.repost].RepostedAt != "" {
			continue
		}
		above, aboveAt := timelineNeighbor(slots, i, -1)
		below, belowAt := timelineNeighbor(slots, i, 1)
		if status := reposts[slot.repost].Status; status != nil {
			if at, err := time.Parse(time.RFC3339Nano, status.PublishedAt); err == nil && (below == "" || at.After(belowAt)) {
				below, belowAt = status.PublishedAt, at
			}
		}
		switch {
		case above != "" && (below == "" || !aboveAt.Before(belowAt)):
			reposts[slot.repost].RepostedAt = above
		case !newest && below != "":
			reposts[slot.repost].RepostedAt = below
		}
	}
}

// timelineNeighbor is the readable time of the nearest own status from slot
// i in direction step (-1 above, 1 below), or "" without one.
func timelineNeighbor(slots []timelineSlot, i, step int) (string, time.Time) {
	for j := i + step; j >= 0 && j < len(slots); j += step {
		if slots[j].repost >= 0 {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, slots[j].at); err == nil {
			return slots[j].at, at
		}
	}
	return "", time.Time{}
}
