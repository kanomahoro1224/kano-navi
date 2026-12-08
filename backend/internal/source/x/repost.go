package x

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// Repost is an own account's repost of another status. X lists a repost with
// the original's ID and publication time, so it has neither of its own. ID is
// the reposted status; Author its author's handle, empty when unknown;
// Status the reposted status as the listing carries it, mapped like a quote,
// or nil when the listing carries none. RetweetID is the repost's own status
// ID, known only when a detail request named it; a post with that ID is
// never stored. The board shows no reposts: the link and the status are
// stored apart from posts.
type Repost struct {
	ID         string
	Author     string
	Status     *Quote
	RetweetID  string
	RepostedAt string
}

// accountRetweet reports whether a vxtwitter detail answer carries a retweet
// and names the account as its author: the account's repost, whether or not
// its reposted status can be read.
func accountRetweet(payload map[string]any, account string) bool {
	return len(object(payload["retweet"])) > 0 && byAccount(payload, account)
}

// byAccount reports whether a vxtwitter status names the account as its
// author, in its user object or its user_screen_name.
func byAccount(status map[string]any, account string) bool {
	by := firstString(object(status["user"]), "screen_name", "screenName")
	if by == "" {
		by = stringValue(status["user_screen_name"])
	}
	return strings.EqualFold(strings.TrimPrefix(by, "@"), account)
}

// detailRepost reads a vxtwitter detail answer for id as the account's
// repost. Such an answer names the reposting account as its author, words
// itself "RT @author: …" and carries the reposted status under retweet. It
// reports false for an answer without a usable retweet or of another
// account, which the caller treats as any other answer.
func detailRepost(payload map[string]any, id, account string) (Repost, bool) {
	if !accountRetweet(payload, account) {
		return Repost{}, false
	}
	original := quoteFrom(object(payload["retweet"]))
	if original == nil || original.ID == id {
		return Repost{}, false
	}
	repostAt := parseDate(first(payload, "date_epoch", "dateEpoch", "created_timestamp", "date", "created_at"))
	if repostAt == "" {
		repostAt = SnowflakeTime(id)
	}
	repost := Repost{ID: original.ID, Author: original.AuthorHandle, RetweetID: id, RepostedAt: repostAt}
	if !original.Unavailable {
		repost.Status = original
	}
	return repost, true
}

// repostedBy is the handle FxTwitter names in a timeline item's reposted_by:
// an author object, or a bare handle.
func repostedBy(status map[string]any) string {
	value := status["reposted_by"]
	handle := stringValue(value)
	if by := object(value); len(by) > 0 {
		handle = firstString(by, "screen_name", "screenName")
	}
	return strings.TrimPrefix(handle, "@")
}

// timelineRepost reads a timeline item as the account's repost: any item
// (including a self-repost) that names the account in reposted_by.
func timelineRepost(status map[string]any, account string) (Repost, bool) {
	id := stringValue(status["id"])
	if !statusIDPattern.MatchString(id) || !strings.EqualFold(repostedBy(status), account) {
		return Repost{}, false
	}
	repost := Repost{ID: id}
	if handle := stringValue(object(status["author"])["screen_name"]); handlePattern.MatchString(handle) {
		repost.Author = handle
	}
	if quoted := quoteFrom(status); quoted != nil && quoted.ID == id && !quoted.Unavailable {
		repost.Status, repost.Author = quoted, quoted.AuthorHandle
	}
	return repost, true
}

// feedReposts reads a vxtwitter profile answer with its newest statuses
// (with_tweets) for the account's reposts, by reposted status ID. A status of
// the account that names a reposted status, by a retweetURL or under retweet
// as a detail answer carries it, is its repost of that status: its own
// tweetID is the repost's ID and its date_epoch the repost's time, else the
// ID's Snowflake time. When one status is listed reposted twice, the newer
// repost counts. An answer that is not the account's profile or has no
// latest_tweets list is invalid; an empty list (a protected account's) is
// not.
func feedReposts(body []byte, account string) (map[string]Repost, error) {
	var payload map[string]any
	if json.Unmarshal(body, &payload) != nil {
		return nil, &Error{Code: ErrInvalidJSON}
	}
	items, isList := payload["latest_tweets"].([]any)
	if !strings.EqualFold(stringValue(payload["screen_name"]), account) || !isList {
		return nil, &Error{Code: ErrInvalidResponse, Err: errors.New("feed without the account's statuses")}
	}
	out := map[string]Repost{}
	for _, item := range items {
		status := object(item)
		if !byAccount(status, account) {
			continue
		}
		own := firstString(status, "tweetID", "tweetId", "id")
		// Like a qrtURL, the retweetURL names the reposted status.
		original := statusIDIn(stringValue(status["retweetURL"]))
		if original == "" {
			if reposted := quoteFrom(object(status["retweet"])); reposted != nil {
				original = reposted.ID
			}
		}
		if !statusIDPattern.MatchString(own) || original == "" || original == own {
			continue
		}
		if seen, ok := out[original]; ok && !idAfter(own, seen.RetweetID) {
			continue
		}
		at := parseDate(first(status, "date_epoch", "dateEpoch"))
		if at == "" {
			at = SnowflakeTime(own)
		}
		out[original] = Repost{ID: original, RetweetID: own, RepostedAt: at}
	}
	return out, nil
}

// dateFeedReposts gives the listing's reposts their own ID and time from the
// account's vxtwitter feed. FxTwitter's timeline lists a repost under the
// reposted status with neither, so the run reads the feed once when a repost
// without its own ID is not in SettledReposts. A failed read records its
// code and leaves every repost as the listing dated it; a repost a
// successful read does not list stays as it is, and RepostFeedRead lets the
// store settle it, since a later feed, which only lists newer statuses, will
// not list it either.
func (a *Adapter) dateFeedReposts(ctx context.Context, account string, opts Options, result *Result) {
	if !slices.ContainsFunc(result.Reposts, func(r Repost) bool { return r.RetweetID == "" && !opts.SettledReposts[r.ID] }) {
		return
	}
	body, err := a.Client.Feed(ctx, account)
	var feed map[string]Repost
	if err == nil {
		feed, err = feedReposts(body, account)
	}
	if err != nil {
		if ctx.Err() == nil {
			result.RepostFeedError = safeCode(err)
		}
		return
	}
	result.RepostFeedRead = true
	for i, r := range result.Reposts {
		if listed, ok := feed[r.ID]; ok && r.RetweetID == "" {
			result.Reposts[i].RetweetID, result.Reposts[i].RepostedAt = listed.RetweetID, listed.RepostedAt
			result.RepostsDated++
		}
	}
}

// APIReposts lists the account's reposts in an X API v2 posts answer: its
// posts that reference a status as retweeted, with the repost's own ID and
// the status when the answer's includes carry it.
func APIReposts(payload map[string]any, account string) []Repost {
	includes := object(payload["includes"])
	users := map[string]map[string]any{}
	for _, item := range list(includes["users"]) {
		if user := object(item); stringValue(user["id"]) != "" {
			users[stringValue(user["id"])] = user
		}
	}
	media := map[string]map[string]any{}
	for _, item := range list(includes["media"]) {
		if m := object(item); stringValue(m["media_key"]) != "" {
			media[stringValue(m["media_key"])] = m
		}
	}
	referenced := map[string]map[string]any{}
	for _, key := range []string{"tweets", "posts"} {
		for _, item := range list(includes[key]) {
			if status := object(item); stringValue(status["id"]) != "" {
				referenced[stringValue(status["id"])] = status
			}
		}
	}
	out := []Repost{}
	seen := map[[2]string]bool{}
	for _, item := range list(payload["data"]) {
		entry := object(item)
		handle := stringValue(users[stringValue(entry["author_id"])]["username"])
		if handle != "" && !strings.EqualFold(handle, account) {
			continue
		}
		id := referenceOf(entry, "retweeted")
		if id == "" {
			continue
		}
		repost := Repost{ID: id}
		if own := stringValue(entry["id"]); statusIDPattern.MatchString(own) && own != id {
			repost.RetweetID = own
		}
		repost.RepostedAt = parseDate(entry["created_at"])
		if repost.RepostedAt == "" && repost.RetweetID != "" {
			repost.RepostedAt = SnowflakeTime(repost.RetweetID)
		}
		// One original can be reposted repeatedly with different own IDs.
		// Each ID must reach the store's durable exclusion set.
		key := [2]string{id, repost.RetweetID}
		if seen[key] {
			continue
		}
		seen[key] = true
		if status, found := referenced[id]; found {
			if author := stringValue(users[stringValue(status["author_id"])]["username"]); handlePattern.MatchString(author) {
				repost.Author = author
			}
			mapped := apiQuote(status, users, media)
			if innerQuoted := referenceOf(status, "quoted"); innerQuoted != "" {
				if innerStatus, innerFound := referenced[innerQuoted]; innerFound {
					mapped["quote"] = apiQuote(innerStatus, users, media)
				} else {
					mapped["qrtURL"] = "https://x.com/i/status/" + innerQuoted
				}
			}
			if quoted := quoteFrom(mapped); quoted != nil && quoted.ID == id && !quoted.Unavailable {
				quoted.AuthorAvatarURL = extractAuthorAvatarURL(users[stringValue(status["author_id"])], nil)
				repost.Status, repost.Author = quoted, quoted.AuthorHandle
			}
		}
		out = append(out, repost)
	}
	return out
}
