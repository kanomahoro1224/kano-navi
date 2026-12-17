package schedule

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yexca/kano-navi/backend/internal/jsvalue"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// This file holds the reads and writes the extractor needs. The store has a
// single connection: every *sql.Rows is drained and
// closed before the next statement, and no transaction spans a provider call.

type queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (e *Extractor) nowISO() string { return sqlite.ISOTime(e.now()) }

func appSetting(ctx context.Context, q queryer, key string) (string, bool, error) {
	var value sql.NullString
	err := q.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value.String, value.Valid, nil
}

// ---- schedule configuration ----

type scheduleConfig struct {
	keywordEnabled bool
	visionEnabled  bool
	messageEnabled bool
	// messageAllPosts sends every X post with text or images through the
	// message route instead of only the posts the local heuristic selects.
	messageAllPosts bool
	keywords        []string
	providerOrder   []string
	// lookbackDays is the extraction lookback: unrequested posts published
	// before since are not candidates. 0 sets no limit and leaves since zero.
	lookbackDays int
	since        time.Time
}

func settingBoolean(value string, fallback bool) bool {
	if value == "" {
		return fallback
	}
	switch jsvalue.ToLower(jsvalue.Trim(value)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return fallback
}

func isListSeparator(r rune) bool { return r == '\n' || r == ',' || r == '，' }

func uniqueTrimmed(values []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		value = jsvalue.Trim(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// parseListText mirrors parseListSetting for a stored string: a JSON array
// wins, anything else is split on newlines and (full-width) commas.
func parseListText(value string) []string {
	if value == "" {
		return []string{}
	}
	if parsed, err := jsvalue.Parse([]byte(value)); err == nil {
		if list, ok := parsed.([]any); ok {
			values := make([]string, len(list))
			for i, item := range list {
				values[i] = jsvalue.String(item)
			}
			return uniqueTrimmed(values)
		}
	}
	return uniqueTrimmed(strings.FieldsFunc(value, isListSeparator))
}

// parseListValues mirrors parseListSetting for an array argument, which the
// original code round-trips through String(array) before splitting.
func parseListValues(values []string) []string {
	joined := strings.Join(values, ",")
	if parsed, err := jsvalue.Parse([]byte(joined)); err == nil {
		if list, ok := parsed.([]any); ok {
			out := make([]string, len(list))
			for i, item := range list {
				out[i] = jsvalue.String(item)
			}
			return uniqueTrimmed(out)
		}
		return uniqueTrimmed(values)
	}
	return uniqueTrimmed(strings.FieldsFunc(joined, isListSeparator))
}

func boundedKeywords(values []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		value = jsvalue.Trim(value)
		if value == "" || jsvalue.Length(value) > 80 || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func (e *Extractor) loadConfig(ctx context.Context) (scheduleConfig, error) {
	var config scheduleConfig
	// setting mirrors getAppSetting(key, process.env.NAME ?? fallback).
	setting := func(key, env, fallback string) (string, error) {
		value, ok, err := appSetting(ctx, e.db, key)
		if err != nil || ok {
			return value, err
		}
		if value, ok = e.lookupEnv(env); ok {
			return value, nil
		}
		return fallback, nil
	}
	enabledSetting, err := setting("schedule_extraction_enabled", "SCHEDULE_EXTRACTION_ENABLED", "1")
	if err != nil {
		return config, err
	}
	legacyEnabled := settingBoolean(enabledSetting, true)
	stages := []struct {
		key, env string
		target   *bool
	}{
		{"schedule_keyword_enabled", "SCHEDULE_KEYWORD_ENABLED", &config.keywordEnabled},
		{"schedule_vision_enabled", "SCHEDULE_VISION_ENABLED", &config.visionEnabled},
		{"schedule_message_enabled", "SCHEDULE_MESSAGE_ENABLED", &config.messageEnabled},
	}
	for _, stage := range stages {
		value, err := setting(stage.key, stage.env, enabledSetting)
		if err != nil {
			return config, err
		}
		*stage.target = settingBoolean(value, legacyEnabled)
	}
	// Unlike the stages, the all-posts switch does not follow
	// schedule_extraction_enabled: it is off unless explicitly enabled.
	allPosts, err := setting("schedule_message_all_posts", "SCHEDULE_MESSAGE_ALL_POSTS", "0")
	if err != nil {
		return config, err
	}
	config.messageAllPosts = settingBoolean(allPosts, false)
	stored, ok, err := appSetting(ctx, e.db, "schedule_keywords")
	if err != nil {
		return config, err
	}
	if !ok {
		stored, ok = e.lookupEnv("SCHEDULE_KEYWORDS")
	}
	if ok {
		config.keywords = boundedKeywords(parseListText(stored))
	} else {
		config.keywords = boundedKeywords(parseListValues(defaultScheduleKeywords))
	}
	settings, err := e.store.SyncSettings(ctx)
	if err != nil {
		return config, err
	}
	if config.lookbackDays = settings.ExtractionLookbackDays; config.lookbackDays > 0 {
		config.since = e.now().Add(-time.Duration(config.lookbackDays) * 24 * time.Hour)
	}
	config.providerOrder, err = queueProviders(ctx, e.db)
	return config, err
}

// ---- providers, models and the queue (read-only apart from the status) ----

type routeTarget struct {
	providerID string
	modelID    string
}

func queueTargets(ctx context.Context, q queryer, route string) ([]routeTarget, error) {
	rows, err := q.QueryContext(ctx, `SELECT r.provider_id, r.model_id
		FROM llm_route_targets r
		JOIN llm_providers p ON p.id = r.provider_id
		WHERE r.route = ? ORDER BY r.priority ASC, r.provider_id ASC, r.model_id ASC`, route)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []routeTarget{}
	for rows.Next() {
		var providerID string
		var modelID sql.NullString
		if err = rows.Scan(&providerID, &modelID); err != nil {
			return nil, err
		}
		out = append(out, routeTarget{providerID, modelID.String})
	}
	return out, rows.Err()
}

func queueProviders(ctx context.Context, q queryer) ([]string, error) {
	targets, err := queueTargets(ctx, q, routeQueue)
	if err != nil {
		return nil, err
	}
	out := []string{}
	seen := map[string]bool{}
	for _, target := range targets {
		if !seen[target.providerID] {
			seen[target.providerID] = true
			out = append(out, target.providerID)
		}
	}
	return out, nil
}

type providerRow struct {
	id         string
	protocol   string
	baseURL    string
	enabled    bool
	timeoutMs  float64
	ciphertext string
}

func columnNumber(value any) float64 {
	switch v := value.(type) {
	case int64:
		return float64(v)
	case float64:
		return v
	case string:
		return jsvalue.Number(v)
	case []byte:
		return jsvalue.NumberOf(string(v), true)
	}
	return 0
}

func llmProvider(ctx context.Context, q queryer, id string) (*providerRow, error) {
	var row providerRow
	var protocol, baseURL, ciphertext sql.NullString
	var enabled sql.NullInt64
	var timeout any
	err := q.QueryRowContext(ctx, `SELECT id, protocol, base_url, enabled, timeout_ms, api_key_ciphertext
		FROM llm_providers WHERE id = ?`, id).
		Scan(&row.id, &protocol, &baseURL, &enabled, &timeout, &ciphertext)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.protocol, row.baseURL = protocol.String, baseURL.String
	row.enabled = enabled.Int64 != 0
	row.timeoutMs = columnNumber(timeout)
	row.ciphertext = ciphertext.String
	return &row, nil
}

type modelRow struct {
	id           string
	enabled      bool
	capabilities []string
}

func llmModel(ctx context.Context, q queryer, providerID, modelID string) (*modelRow, error) {
	var row modelRow
	var tags sql.NullString
	var enabled sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT model_id, tags_json, enabled FROM llm_models
		WHERE provider_id = ? AND model_id = ?`, providerID, modelID).Scan(&row.id, &tags, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.enabled = enabled.Int64 != 0
	row.capabilities = modelCapabilities(tags.String)
	return &row, nil
}

func (e *Extractor) updateProviderStatus(ctx context.Context, id, status, message string) error {
	timestamp := e.nowISO()
	_, err := e.db.ExecContext(ctx, `UPDATE llm_providers SET last_status=?, last_error=?,
		last_checked_at=?, updated_at=? WHERE id=?`,
		nullable(status), nullable(jsvalue.Slice(message, 500)), timestamp, timestamp, id)
	return err
}

// ---- posts ----

type post struct {
	// source is the post's source, x or bilibili.
	source      string
	id          string
	postType    string
	label       string
	text        string
	publishedAt string
	url         string
	mediaURL    string
	mediaURLs   []any
	// raw holds the image lists the stored source record declares
	// (sqlite schedule_media_json), the only part of it the extractor reads.
	raw      *jsvalue.Object
	llmRoute string
	// stamp is the post's input stamp for the detection stage that listed
	// it (sqlite.ScheduleInputStampSQL), empty for a requested post.
	// settled: the post's state records a success or uncertain result for
	// exactly this stamp and no request, so judging it finds that result.
	stamp   string
	settled bool
	// quote is the wording of the status the post quotes, as the public
	// pages show it, or empty: without a quote, with an unavailable one, or
	// with one an operator hid.
	quote quotedContext
}

// quotedContext is a quoted status's author and text. The author is an X
// status's handle, or the display name of a dynamic a Bilibili forward
// forwards (forward set), whose handle is only a mid.
type quotedContext struct {
	author, text string
	forward      bool
}

// quoteContextOf reads the quote projection the public pages show on a post
// of the source. The caller passes NULL for a hidden quote.
func quoteContextOf(source string, stored sql.NullString) quotedContext {
	if !stored.Valid || stored.String == "" {
		return quotedContext{}
	}
	// The input stamp reads the projection through the same decoder.
	quote, ok := sqlite.DecodeScheduleQuote(stored.String)
	if !ok || quote.Unavailable || jsvalue.Trim(quote.Text) == "" {
		return quotedContext{}
	}
	if source == "bilibili" {
		return quotedContext{author: quote.AuthorName, text: quote.Text, forward: true}
	}
	return quotedContext{author: quote.AuthorHandle, text: quote.Text}
}

// matchText is the wording the message heuristic and the source platform read:
// the post's own text and the text it quotes.
func (p post) matchText() string {
	if p.quote.text == "" {
		return p.text
	}
	return p.text + "\n" + p.quote.text
}

// rawObjectOf returns a stored JSON object, or nil for anything else.
func rawObjectOf(rawJSON sql.NullString) *jsvalue.Object {
	if !rawJSON.Valid || rawJSON.String == "" {
		return nil
	}
	parsed, err := jsvalue.Parse([]byte(rawJSON.String))
	if err != nil {
		return nil
	}
	root, _ := parsed.(*jsvalue.Object)
	return root
}

// declaredMediaURLs mirrors declaredPostMediaUrls: every spelling the two
// writers used for a post's media list, de-duplicated in declaration order.
func (p post) declaredMediaURLs() []string {
	values := append([]any{}, p.mediaURLs...)
	if p.mediaURL != "" {
		values = append(values, p.mediaURL)
	}
	// The input stamp covers the same properties.
	for _, key := range sqlite.ScheduleMediaKeys {
		value, ok := p.raw.Get(key)
		if !ok {
			continue
		}
		if list, isArray := value.([]any); isArray {
			values = append(values, list...)
		} else {
			values = append(values, value)
		}
	}
	out := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		text, isString := value.(string)
		if !isString {
			continue
		}
		text = jsvalue.Trim(text)
		if text == "" || seen[text] {
			continue
		}
		seen[text] = true
		out = append(out, text)
	}
	return out
}

const jsSpaceClass = `[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`

var (
	// JavaScript's \s covers Unicode spaces (notably U+3000) and its dot
	// excludes every line terminator, so both are spelled out for RE2.
	noticeLabelPattern     = regexp.MustCompile(`(?i)(?:notice|schedule|日程|告知|お知らせ|公告)`)
	scheduleMessagePattern = regexp.MustCompile(`(?i)(?:今日|明日|明後日|今週|来週|(?:\d{1,2})` + jsSpaceClass + `*[/:月日]` + jsSpaceClass + `*(?:\d{1,2})?|(?:\d{1,2})` + jsSpaceClass + `*時)|(?:配信|放送|出演|イベント|ライブ|開始|開催|予定|告知)`)
	// bilibiliMessagePattern adds the Chinese date, time and scheduling words
	// of a Bilibili dynamic to the single-message heuristic.
	bilibiliMessagePattern = regexp.MustCompile(`(?:今天|明天|后天|\d{1,2}` + jsSpaceClass + `*点|北京时间|直播|开播|播|开始|预约|上传|投稿)`)
	scheduleBoardPattern   = regexp.MustCompile(`(?i)(?:\b(?:weekly(?:` + jsSpaceClass + `|[_-])+)?schedule(?:(?:` + jsSpaceClass + `|[_-])+(?:board|table))?\b|\bthis` + jsSpaceClass + `+week(?:'s)?` + jsSpaceClass + `+schedule\b|スケジュール|予定表|(?:今週|来週|今月|週間)[^\n\r\x{2028}\x{2029}]{0,4}(?:予定|スケジュール))`)
)

// isLikelyScheduleBoardText mirrors server/schedule-asset.ts.
func isLikelyScheduleBoardText(value string) bool {
	return scheduleBoardPattern.MatchString(value)
}

// listCandidatePosts selects the posts a detector stage scans. With allPosts,
// the message stage takes every post that has text or images. A post the
// public pages leave out (sqlite.PostVisibleSQL), or one published before
// since (the extraction lookback, unless zero), is never a candidate. read counts the rows the stage scanned. Each post
// carries its input stamp for the stage and whether it is settled: its
// state is the one a cache hit of a success or uncertain result on this
// stage's route writes, recorded for exactly this stamp, with no request
// and no failure.
func (e *Extractor) listCandidatePosts(ctx context.Context, keywords []string, detectionType string, allPosts bool, since time.Time) (out []post, read int, err error) {
	lowered := []string{}
	for _, keyword := range boundedKeywords(parseListValues(keywords)) {
		lowered = append(lowered, jsvalue.ToLower(keyword))
	}
	cutoff := ""
	if !since.IsZero() {
		cutoff = since.UTC().Format(time.RFC3339Nano)
	}
	rows, err := e.db.QueryContext(ctx, `SELECT p.source, p.id, p.type, p.label, p.text, p.published_at, p.url, p.media_url,
		schedule_media_json(p.raw_json),
		CASE WHEN p.quote_hidden_at IS NULL THEN p.quote_json END,
		`+sqlite.ScheduleInputStampSQL("p")+`,
		s.status IN ('success', 'uncertain') AND s.reprocess_requested = 0 AND s.route = ? AND s.last_error IS NULL
			AND s.failure_count = 0 AND s.failure_fingerprint IS NULL AND s.next_attempt_at IS NULL,
		s.settled_stamp
		FROM posts p LEFT JOIN post_llm_states s ON s.post_id = p.id
		WHERE p.source IN ('x','bilibili') AND `+sqlite.PostVisibleSQL("p")+`
			AND (? = '' OR julianday(p.published_at) >= julianday(?))
		ORDER BY julianday(p.published_at) DESC, p.id`, detectionType, extractorVersion, routeForDetectionType(detectionType), cutoff, cutoff)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out = []post{}
	for rows.Next() {
		read++
		var item post
		var postType, label, text, publishedAt, postURL, mediaURL, rawJSON, quoteJSON, settledStamp sql.NullString
		var resolved sql.NullBool
		if err = rows.Scan(&item.source, &item.id, &postType, &label, &text, &publishedAt, &postURL, &mediaURL, &rawJSON, &quoteJSON,
			&item.stamp, &resolved, &settledStamp); err != nil {
			return nil, read, err
		}
		item.settled = !e.ignoreSettled && resolved.Bool && settledStamp.Valid && settledStamp.String == item.stamp
		item.quote = quoteContextOf(item.source, quoteJSON)
		item.postType, item.label, item.text = postType.String, label.String, text.String
		item.publishedAt, item.url, item.mediaURL = publishedAt.String, postURL.String, mediaURL.String
		item.raw = rawObjectOf(rawJSON)
		item.mediaURLs = []any{}
		if list, ok := arrayProperty(item.raw, "media_urls"); ok {
			item.mediaURLs = list
		} else if list, ok = arrayProperty(item.raw, "mediaUrls"); ok {
			item.mediaURLs = list
		} else if item.mediaURL != "" {
			item.mediaURLs = []any{item.mediaURL}
		}
		matchesKeyword := func() bool {
			haystack := jsvalue.ToLower(item.label + " " + item.text)
			for _, keyword := range lowered {
				if strings.Contains(haystack, keyword) {
					return true
				}
			}
			return false
		}
		selected := false
		switch {
		case detectionType != "message":
			selected = matchesKeyword()
		case allPosts:
			selected = jsvalue.Trim(item.matchText()) != "" || len(item.mediaURLs) > 0
		case jsvalue.Trim(item.matchText()) == "":
			selected = len(item.mediaURLs) > 0 && noticeLabelPattern.MatchString(item.postType+" "+item.label)
		default:
			// The quoted wording counts: a post that only points at a quoted
			// announcement carries its schedule there.
			selected = matchesKeyword() || scheduleMessagePattern.MatchString(item.matchText()) ||
				item.source == "bilibili" && bilibiliMessagePattern.MatchString(item.matchText())
		}
		if selected {
			out = append(out, item)
		}
	}
	return out, read, rows.Err()
}

func arrayProperty(root *jsvalue.Object, key string) ([]any, bool) {
	value, ok := root.Get(key)
	if !ok {
		return nil, false
	}
	list, isArray := value.([]any)
	return list, isArray
}

// listRequestedPosts lists operator reprocess requests, whatever their age:
// the extraction lookback bounds only unrequested posts. A request for a
// post the public pages leave out waits until the post is shown again.
func (e *Extractor) listRequestedPosts(ctx context.Context, limit int) ([]post, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT p.source, p.id, p.text, p.published_at, p.url, p.media_url,
		schedule_media_json(p.raw_json), s.route, CASE WHEN p.quote_hidden_at IS NULL THEN p.quote_json END
		FROM posts p LEFT JOIN post_llm_states s ON s.post_id = p.id
		WHERE s.reprocess_requested = 1 AND `+sqlite.PostVisibleSQL("p")+`
		ORDER BY julianday(p.published_at) DESC, p.id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []post{}
	for rows.Next() {
		var item post
		var text, publishedAt, postURL, mediaURL, rawJSON, route, quoteJSON sql.NullString
		if err = rows.Scan(&item.source, &item.id, &text, &publishedAt, &postURL, &mediaURL, &rawJSON, &route, &quoteJSON); err != nil {
			return nil, err
		}
		item.quote = quoteContextOf(item.source, quoteJSON)
		item.text, item.publishedAt, item.url = text.String, publishedAt.String, postURL.String
		item.mediaURL, item.llmRoute = mediaURL.String, route.String
		item.raw = rawObjectOf(rawJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}

// ---- post LLM state ----

type postState struct {
	lastAttemptAt      string
	reprocessRequested bool
	// failureCount counts consecutive failed extractions of the input named by
	// failureFingerprint. nextAttemptAt is empty once automatic retries stop.
	failureCount       int
	failureFingerprint string
	nextAttemptAt      string
	// stored is the row as written, NULLs kept, for holds.
	stored storedState
}

// storedState is the part of a post_llm_states row markPost writes, apart
// from updated_at, with its NULLs.
type storedState struct {
	status, route, lastAttemptAt, lastProcessedAt, lastError sql.NullString
	failureFingerprint, nextAttemptAt, settledStamp          sql.NullString
	lastExtractionID, reprocess, failureCount                sql.NullInt64
}

const postStateColumns = `status, route, last_attempt_at, last_processed_at,
	last_error, last_extraction_id, reprocess_requested,
	failure_count, failure_fingerprint, next_attempt_at, settled_stamp`

func scanPostState(row rowScanner, leading ...any) (*postState, error) {
	var stored storedState
	err := row.Scan(append(leading, &stored.status, &stored.route, &stored.lastAttemptAt, &stored.lastProcessedAt,
		&stored.lastError, &stored.lastExtractionID, &stored.reprocess,
		&stored.failureCount, &stored.failureFingerprint, &stored.nextAttemptAt, &stored.settledStamp)...)
	if err != nil {
		return nil, err
	}
	return &postState{
		lastAttemptAt:      stored.lastAttemptAt.String,
		reprocessRequested: stored.reprocess.Int64 != 0,
		failureCount:       int(stored.failureCount.Int64),
		failureFingerprint: stored.failureFingerprint.String,
		nextAttemptAt:      stored.nextAttemptAt.String,
		stored:             stored,
	}, nil
}

func getPostState(ctx context.Context, q queryer, postID string) (*postState, error) {
	state, err := scanPostState(q.QueryRowContext(ctx, `SELECT `+postStateColumns+`
		FROM post_llm_states WHERE post_id = ?`, postID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return state, err
}

// listPostStates reads every post_llm_states row in one query, keyed by post.
// A post without a row has no entry, as getPostState returns nil for it.
func listPostStates(ctx context.Context, q queryer) (map[string]*postState, error) {
	rows, err := q.QueryContext(ctx, `SELECT post_id, `+postStateColumns+` FROM post_llm_states`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*postState{}
	for rows.Next() {
		var postID string
		state, err := scanPostState(rows, &postID)
		if err != nil {
			return nil, err
		}
		out[postID] = state
	}
	return out, rows.Err()
}

// holds reports whether markPost(update) would store exactly this row again
// apart from updated_at, so the write can be left out. It mirrors markPost's
// statement.
func (s *postState) holds(update stateUpdate) bool {
	if s == nil {
		return false
	}
	row := s.stored
	// A write that yields to a pending request is never counted as a repeat.
	if !update.answersRequest && row.reprocess.Int64 == 1 {
		return false
	}
	same := func(stored sql.NullString, value string) bool {
		return stored.Valid && stored.String == value
	}
	// An empty value is stored as NULL in last_error and keeps the stored
	// value in the other columns.
	kept := func(stored sql.NullString, value string) bool {
		return value == "" || same(stored, value)
	}
	status := normalizedPostStatus(update.status)
	// An update without a request flag keeps the stored one.
	flagKept := row.reprocess.Valid
	if update.reprocess != nil {
		flag := int64(0)
		if *update.reprocess {
			flag = 1
		}
		flagKept = flagKept && row.reprocess.Int64 == flag
	}
	if !same(row.status, status) || !kept(row.route, update.route) ||
		!kept(row.lastAttemptAt, update.lastAttemptAt) || !kept(row.lastProcessedAt, update.lastProcessedAt) ||
		row.lastError.Valid != (update.lastError != "") || (update.lastError != "" && row.lastError.String != update.lastError) ||
		(update.lastExtractionID > 0 && (!row.lastExtractionID.Valid || row.lastExtractionID.Int64 != update.lastExtractionID)) ||
		!flagKept {
		return false
	}
	stamp := update.settledStampFor(status)
	if row.settledStamp.Valid != (stamp != "") || row.settledStamp.String != stamp {
		return false
	}
	if settledStatus(status) {
		return row.failureCount.Valid && row.failureCount.Int64 == 0 && !row.failureFingerprint.Valid && !row.nextAttemptAt.Valid
	}
	return true
}

// recordFailure stores the consecutive failure count of one input and when
// the automatic scan may try it again; an empty retryAt stops retries. A
// request made during the attempts keeps the backoff it cleared.
func (e *Extractor) recordFailure(ctx context.Context, postID, fingerprint string, count int, retryAt string) error {
	_, err := e.db.ExecContext(ctx, `UPDATE post_llm_states SET failure_count=?,
		failure_fingerprint=?, next_attempt_at=? WHERE post_id=? AND reprocess_requested=0`,
		count, fingerprint, nullable(retryAt), postID)
	return err
}

var postStatuses = map[string]bool{
	"never": true, "queued": true, "running": true, "success": true,
	"uncertain": true, "failed": true, "skipped": true,
}

// normalizedPostStatus is the status markPost stores for a requested one.
func normalizedPostStatus(value string) string {
	status := jsvalue.ToLower(jsvalue.Trim(value))
	if !postStatuses[status] {
		return "never"
	}
	return status
}

// settledStatus: a success or uncertain outcome, cached or not.
func settledStatus(status string) bool { return status == "success" || status == "uncertain" }

type stateUpdate struct {
	status           string
	route            string
	lastAttemptAt    string
	lastProcessedAt  string
	lastError        string
	lastExtractionID int64
	// reprocess nil keeps the stored request flag.
	reprocess *bool
	// answersRequest marks the start of a requested post's first model call,
	// which consumes the request, and a requested post's skip. Every other
	// write yields to a request made since the post was judged: it records
	// times and extraction but keeps the request's status, route, error and
	// backoff, with no settled stamp, so the next scan runs it.
	answersRequest bool
	// stamp is the input stamp a success or uncertain outcome records as the
	// post's settled stamp; every other outcome clears it.
	stamp string
}

// settledStampFor is the settled stamp markPost stores with status.
func (u stateUpdate) settledStampFor(status string) string {
	if settledStatus(status) {
		return u.stamp
	}
	return ""
}

// markPost mirrors markPostLlm + upsertPostLlmState. Empty strings are stored
// as NULL, and NULL keeps the previous route, timestamps and extraction ID;
// an update without a request flag keeps the stored one.
// A success or uncertain outcome, cached or not, clears the failure backoff;
// every other status keeps it. The settled stamp is the update's for a
// success or uncertain outcome and NULL for every other. See stateUpdate for
// a write that yields to a pending request.
func (e *Extractor) markPost(ctx context.Context, postID string, update stateUpdate) error {
	if postID == "" {
		return nil
	}
	// A nil request flag keeps the stored one, read and written in the same
	// statement, so a request an operator makes meanwhile is not lost.
	var flag any
	if update.reprocess != nil {
		flag = 0
		if *update.reprocess {
			flag = 1
		}
	}
	status := jsvalue.ToLower(jsvalue.Trim(update.status))
	if !postStatuses[status] {
		status = "never"
	}
	var extractionID any
	if update.lastExtractionID > 0 {
		extractionID = update.lastExtractionID
	}
	// SET expressions read the stored row: yields sees the request found before.
	const yields = `(?11 = 0 AND post_llm_states.reprocess_requested = 1)`
	const clears = `(NOT ` + yields + ` AND excluded.status IN ('success', 'uncertain'))`
	_, err := e.db.ExecContext(ctx, `INSERT INTO post_llm_states (
			post_id, status, route, last_attempt_at, last_processed_at,
			last_error, last_extraction_id, reprocess_requested, updated_at, settled_stamp
		) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, COALESCE(?8, 0), ?9, ?10)
		ON CONFLICT(post_id) DO UPDATE SET
			status=CASE WHEN `+yields+` THEN post_llm_states.status ELSE excluded.status END,
			route=CASE WHEN `+yields+` THEN post_llm_states.route ELSE COALESCE(excluded.route, post_llm_states.route) END,
			last_attempt_at=COALESCE(excluded.last_attempt_at, post_llm_states.last_attempt_at),
			last_processed_at=COALESCE(excluded.last_processed_at, post_llm_states.last_processed_at),
			last_error=CASE WHEN `+yields+` THEN post_llm_states.last_error ELSE excluded.last_error END,
			last_extraction_id=COALESCE(excluded.last_extraction_id, post_llm_states.last_extraction_id),
			reprocess_requested=CASE WHEN `+yields+` THEN post_llm_states.reprocess_requested ELSE COALESCE(?8, post_llm_states.reprocess_requested) END,
			updated_at=excluded.updated_at,
			failure_count=CASE WHEN `+clears+` THEN 0 ELSE post_llm_states.failure_count END,
			failure_fingerprint=CASE WHEN `+clears+` THEN NULL ELSE post_llm_states.failure_fingerprint END,
			next_attempt_at=CASE WHEN `+clears+` THEN NULL ELSE post_llm_states.next_attempt_at END,
			settled_stamp=CASE WHEN `+yields+` THEN NULL ELSE excluded.settled_stamp END`,
		postID, status, nullable(update.route), nullable(update.lastAttemptAt),
		nullable(update.lastProcessedAt), nullable(update.lastError), extractionID, flag, e.nowISO(),
		nullable(update.settledStampFor(status)), update.answersRequest)
	return err
}

// ---- schedule extractions ----

type extractionRow struct {
	id         int64
	model      string
	status     string
	resultJSON sql.NullString
	updatedAt  string
}

func getExtraction(ctx context.Context, q queryer, source, sourceItemID, fingerprint, version string) (*extractionRow, error) {
	var row extractionRow
	var model, status, updatedAt sql.NullString
	err := q.QueryRowContext(ctx, `SELECT id, model, status, result_json, updated_at
		FROM schedule_extractions
		WHERE source=? AND source_item_id=? AND content_fingerprint=?
			AND extractor_version=?`, source, sourceItemID, fingerprint, version).
		Scan(&row.id, &model, &status, &row.resultJSON, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.model, row.status, row.updatedAt = model.String, status.String, updatedAt.String
	return &row, nil
}

// latestExtraction is the most recent extraction of this input by any queue
// target, matched on the extractor version up to the target identity.
func latestExtraction(ctx context.Context, q queryer, source, sourceItemID, fingerprint, versionPrefix string) (*extractionRow, error) {
	var row extractionRow
	var model, status, updatedAt sql.NullString
	err := q.QueryRowContext(ctx, `SELECT id, model, status, result_json, updated_at
		FROM schedule_extractions
		WHERE source=? AND source_item_id=? AND content_fingerprint=?
			AND substr(extractor_version, 1, ?)=?
		ORDER BY updated_at DESC, id DESC LIMIT 1`,
		source, sourceItemID, fingerprint, len(versionPrefix), versionPrefix).
		Scan(&row.id, &model, &status, &row.resultJSON, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.model, row.status, row.updatedAt = model.String, status.String, updatedAt.String
	return &row, nil
}

// upsertExtraction stores result (nil -> NULL) the way JSON.stringify did.
func (e *Extractor) upsertExtraction(ctx context.Context, source, sourceItemID, fingerprint, version, model, status string, result any, message string) (*extractionRow, error) {
	timestamp := e.nowISO()
	var resultJSON any
	if result != nil {
		resultJSON = jsvalue.Stringify(result)
	}
	_, err := e.db.ExecContext(ctx, `INSERT INTO schedule_extractions (
			source, source_item_id, content_fingerprint, extractor_version,
			model, status, result_json, error, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(source, source_item_id, content_fingerprint, extractor_version)
		DO UPDATE SET model=excluded.model, status=excluded.status,
			result_json=excluded.result_json, error=excluded.error,
			updated_at=excluded.updated_at`,
		source, sourceItemID, fingerprint, version, model, status, resultJSON, nullable(message), timestamp, timestamp)
	if err != nil {
		return nil, err
	}
	row, err := getExtraction(ctx, e.db, source, sourceItemID, fingerprint, version)
	if err == nil && row == nil {
		err = sql.ErrNoRows
	}
	return row, err
}

// ---- cached media ----

type mediaAsset struct {
	id        string
	cachePath string
	mimeType  string
	sha256    string
	status    string
}

func getMediaAsset(ctx context.Context, q queryer, id string) (*mediaAsset, error) {
	if !mediaIDPattern.MatchString(id) {
		return nil, nil
	}
	var cachePath, mimeType, hash, status sql.NullString
	err := q.QueryRowContext(ctx, `SELECT cache_path, mime_type, sha256, status FROM media_assets WHERE id = ?`, id).
		Scan(&cachePath, &mimeType, &hash, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &mediaAsset{id, cachePath.String, mimeType.String, hash.String, status.String}, nil
}

func postImageLinks(ctx context.Context, q queryer, postID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT media_id FROM media_links
		WHERE owner_type = 'post' AND owner_id = ? AND role = 'post-image'
		ORDER BY position, id`, postID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func insideDirectory(candidate, root string) bool {
	return strings.HasPrefix(candidate, root+string(filepath.Separator))
}

// mediaRoot is the runtime data directory cache files resolve under, with
// its symlinks resolved; ok is false without a usable one. dirs keeps each
// cache directory's resolved path, so a scan resolves a directory its files
// share once.
type mediaRoot struct {
	root, resolved string
	ok             bool
	dirs           map[string]string
}

// mediaRoot resolves the data directory once, for a scan that checks many
// cache files.
func (e *Extractor) mediaRoot() mediaRoot {
	root := e.store.DataRoot()
	if root == "" {
		return mediaRoot{}
	}
	root = filepath.Clean(root)
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return mediaRoot{}
	}
	return mediaRoot{root: root, resolved: resolved, ok: true, dirs: map[string]string{}}
}

// resolve is filepath.EvalSymlinks of a cache file with its directory
// resolved once: a file that is not itself a symlink resolves inside its
// directory's resolved path, and a symlink is resolved whole. It returns
// the file's information as os.Stat reports it.
func (m mediaRoot) resolve(candidate string) (string, os.FileInfo, error) {
	dir, name := filepath.Split(candidate)
	resolvedDir, known := m.dirs[dir]
	if !known {
		var err error
		if resolvedDir, err = filepath.EvalSymlinks(dir); err != nil {
			return "", nil, err
		}
		m.dirs[dir] = resolvedDir
	}
	path := filepath.Join(resolvedDir, name)
	info, err := os.Lstat(path)
	if err != nil {
		return "", nil, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return path, info, nil
	}
	if path, err = filepath.EvalSymlinks(candidate); err != nil {
		return "", nil, err
	}
	info, err = os.Stat(path)
	return path, info, err
}

// cachedFile resolves a database cache path to a regular file inside the
// runtime data directory, following the namespace rules of
// resolveMediaCachePath and rejecting symlinks that leave the data root.
func (e *Extractor) cachedFile(relative string) (string, bool) {
	return e.mediaRoot().file(relative)
}

func (m mediaRoot) file(relative string) (string, bool) {
	if !m.ok || strings.TrimSpace(relative) == "" {
		return "", false
	}
	normalized := strings.ReplaceAll(relative, `\`, "/")
	if strings.ContainsRune(normalized, 0) || strings.HasPrefix(normalized, "/") || filepath.IsAbs(normalized) || filepath.VolumeName(normalized) != "" {
		return "", false
	}
	parts := strings.Split(normalized, "/")
	for _, part := range parts {
		if part == ".." {
			return "", false
		}
	}
	base := m.root
	if strings.HasPrefix(normalized, "sha256/") {
		base = filepath.Join(m.root, "cache", "media")
	} else {
		switch strings.ToLower(jsvalue.Trim(parts[0])) {
		case "x", "youtube", "bilibili", "avatar":
		default:
			return "", false
		}
	}
	candidate := filepath.Join(base, filepath.FromSlash(normalized))
	if !insideDirectory(candidate, base) {
		return "", false
	}
	resolved, info, err := m.resolve(candidate)
	if err != nil || !insideDirectory(resolved, m.resolved) || !info.Mode().IsRegular() {
		return "", false
	}
	return resolved, true
}

// ---- schedule image reviews ----

type assetReview struct {
	id                  string
	url                 string
	sourceURL           sql.NullString
	assetVersion        int64
	llmStatus           string
	llmConfidence       sql.NullFloat64
	llmText             string
	llmReason           string
	llmEvidence         string
	llmModel            string
	llmCheckedAt        string
	llmInputFingerprint string
	// llmImageSHA is the hash of the image the verdict judged, "" when
	// unknown (a verdict stored before it was recorded).
	llmImageSHA        string
	manualStatus       string
	reviewUpdatedAt    string
	sourceMatchesBoard bool
	// checkStatus and checkAt are the latest check that left the stored
	// verdict in place (running, failed or skipped), or "".
	checkStatus string
	checkAt     string
}

// The source post text is read from raw_json so a quoted post counts the same
// way it did when sync promoted the image. json_valid keeps one malformed row
// from failing the whole step; such a row falls back to its text column.
const assetReviewColumns = `a.id, a.url, a.source_url, a.asset_version,
	(SELECT COALESCE(CASE WHEN json_valid(p.raw_json) THEN json_extract(p.raw_json, '$.search_text') END, p.text)
		FROM posts p WHERE p.url = a.source_url
		ORDER BY p.published_at DESC LIMIT 1),
	r.llm_status, r.llm_confidence, r.llm_text, r.llm_reason, r.llm_evidence, r.llm_model,
	r.llm_checked_at, r.llm_input_fingerprint, r.llm_image_sha256,
	COALESCE(r.manual_status, 'unreviewed'), r.updated_at, r.check_status, r.check_at`

var (
	assetLLMStatuses = map[string]bool{
		"pending": true, "running": true, "schedule": true, "not_schedule": true,
		"uncertain": true, "failed": true, "skipped": true,
	}
	assetManualStatuses = map[string]bool{"unreviewed": true, "schedule": true, "not_schedule": true}
)

func normalizedAssetLLMStatus(value string) string {
	if value == "" {
		return "pending"
	}
	value = jsvalue.ToLower(jsvalue.Trim(value))
	if assetLLMStatuses[value] {
		return value
	}
	return "pending"
}

type rowScanner interface{ Scan(dest ...any) error }

func scanAssetReview(row rowScanner) (*assetReview, error) {
	var review assetReview
	var sourceText, llmStatus, llmText, reason, evidence, model, checkedAt, fingerprint, imageSHA, manual, updatedAt, checkStatus, checkAt sql.NullString
	err := row.Scan(&review.id, &review.url, &review.sourceURL, &review.assetVersion, &sourceText,
		&llmStatus, &review.llmConfidence, &llmText, &reason, &evidence, &model, &checkedAt, &fingerprint, &imageSHA,
		&manual, &updatedAt, &checkStatus, &checkAt)
	if err != nil {
		return nil, err
	}
	review.llmStatus = normalizedAssetLLMStatus(llmStatus.String)
	review.manualStatus = jsvalue.ToLower(jsvalue.Trim(manual.String))
	if !assetManualStatuses[review.manualStatus] {
		review.manualStatus = "unreviewed"
	}
	review.llmText, review.llmReason, review.llmEvidence, review.llmModel = llmText.String, reason.String, evidence.String, model.String
	review.llmCheckedAt, review.llmInputFingerprint, review.llmImageSHA = checkedAt.String, fingerprint.String, imageSHA.String
	review.reviewUpdatedAt = updatedAt.String
	review.checkStatus, review.checkAt = checkStatus.String, checkAt.String
	review.sourceMatchesBoard = !sourceText.Valid || isLikelyScheduleBoardText(sourceText.String)
	return &review, nil
}

func getAssetReview(ctx context.Context, q queryer, assetID string) (*assetReview, error) {
	review, err := scanAssetReview(q.QueryRowContext(ctx, `SELECT `+assetReviewColumns+`
		FROM assets a LEFT JOIN schedule_asset_reviews r ON r.asset_id = a.id
		WHERE a.id = ? AND a.kind = 'schedule' AND `+sqlite.LiveScheduleAssetSQL("a"), assetID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return review, err
}

func listAssetReviews(ctx context.Context, q queryer) ([]*assetReview, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+assetReviewColumns+`
		FROM assets a LEFT JOIN schedule_asset_reviews r ON r.asset_id = a.id
		WHERE a.kind = 'schedule' AND `+sqlite.LiveScheduleAssetSQL("a")+`
		ORDER BY COALESCE(a.week_start, a.updated_at) DESC, a.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*assetReview{}
	for rows.Next() {
		review, err := scanAssetReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, review)
	}
	return out, rows.Err()
}

type reviewUpdate struct {
	assetID       string
	expectURL     string
	expectVersion int64
	// expectSHA is checked only when the caller already resolved the image.
	expectSHA           string
	llmStatus           string
	llmConfidence       *float64
	llmText             string
	llmReason           string
	llmEvidence         string
	llmModel            string
	llmCheckedAt        string
	llmInputFingerprint string
	// llmImageSHA is the hash of the image a verdict judged.
	llmImageSHA string
}

// keepsVerdict reports whether a write leaves the stored model verdict in
// place: a check that is running, failed or skipped (save for an asset
// without an image) of the very image the verdict judged (shownSHA is the
// image the asset shows now) records only the check (check_*), so the
// verdict and the image's public visibility stand until a check returns a
// new one. A verdict on another image, or one that did not record its
// image, never stands for the image shown now: the write replaces it.
func keepsVerdict(current *assetReview, update reviewUpdate, shownSHA string) bool {
	return !classifications[update.llmStatus] && classifications[current.llmStatus] &&
		!(update.llmStatus == "skipped" && update.llmReason == "no_image") &&
		current.llmImageSHA != "" && current.llmImageSHA == shownSHA
}

// settleCachedVerdict records, on a cache hit, that the stored verdict
// judged the image shown now (sha), and forgets a check that left the
// verdict in place.
func (e *Extractor) settleCachedVerdict(ctx context.Context, review *assetReview, sha string) error {
	if review.checkStatus == "" && review.llmImageSHA == sha {
		return nil
	}
	_, err := e.db.ExecContext(ctx, `UPDATE schedule_asset_reviews SET check_status=NULL, check_reason=NULL, check_at=NULL, llm_image_sha256=?
		WHERE asset_id=? AND llm_input_fingerprint=?`, sha, review.id, review.llmInputFingerprint)
	return err
}

// upsertAssetReview writes a model verdict only while the asset still shows
// the image that was sent. It never touches the manual review columns of an
// existing row, and reports applied=false for a replaced or removed asset. A
// verdict clears the recorded check; see keepsVerdict for a check that
// leaves the verdict in place. A lost workflow lease writes nothing.
func (e *Extractor) upsertAssetReview(ctx context.Context, update reviewUpdate) (bool, error) {
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err = sqlite.FenceSourceWrite(ctx, tx); err != nil {
		return false, err
	}
	assetID := jsvalue.Trim(update.assetID)
	if assetID == "" {
		return false, nil
	}
	current, err := getAssetReview(ctx, tx, assetID)
	if err != nil || current == nil {
		return false, err
	}
	if current.url != update.expectURL || current.assetVersion != update.expectVersion {
		return false, nil
	}
	// shownSHA is the image the asset shows now: the one the caller resolved,
	// or else the cache's current hash, which a download in progress keeps
	// until it replaces the file.
	shownSHA := update.expectSHA
	if update.expectSHA != "" || classifications[current.llmStatus] {
		media, err := getMediaAsset(ctx, tx, mediaIDForSourceURL(current.url))
		if err != nil {
			return false, err
		}
		if update.expectSHA != "" && (media == nil || media.sha256 != update.expectSHA) {
			return false, nil
		}
		if shownSHA == "" && media != nil {
			shownSHA = media.sha256
		}
	}
	if keepsVerdict(current, update, shownSHA) {
		checkAt := update.llmCheckedAt
		if checkAt == "" {
			checkAt = e.nowISO()
		}
		if _, err = tx.ExecContext(ctx, `UPDATE schedule_asset_reviews SET check_status=?, check_reason=?, check_at=?, updated_at=?
			WHERE asset_id=?`, update.llmStatus, nullable(update.llmReason), checkAt, e.nowISO(), assetID); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	var confidence any
	if update.llmConfidence != nil && jsvalue.Finite(*update.llmConfidence) {
		confidence = min(1, max(0, *update.llmConfidence))
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO schedule_asset_reviews (
			asset_id, llm_status, llm_confidence, llm_text, llm_reason, llm_evidence,
			llm_model, llm_checked_at, llm_input_fingerprint, llm_image_sha256, manual_status, manual_reason,
			manual_checked_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'unreviewed', NULL, NULL, ?)
		ON CONFLICT(asset_id) DO UPDATE SET
			llm_status=excluded.llm_status,
			llm_confidence=excluded.llm_confidence,
			llm_text=excluded.llm_text,
			llm_reason=excluded.llm_reason,
			llm_evidence=excluded.llm_evidence,
			llm_model=excluded.llm_model,
			llm_checked_at=excluded.llm_checked_at,
			llm_input_fingerprint=excluded.llm_input_fingerprint,
			llm_image_sha256=excluded.llm_image_sha256,
			check_status=NULL, check_reason=NULL, check_at=NULL,
			updated_at=excluded.updated_at`,
		assetID, normalizedAssetLLMStatus(update.llmStatus), confidence, nullable(update.llmText), nullable(update.llmReason),
		nullable(update.llmEvidence), nullable(update.llmModel), nullable(update.llmCheckedAt),
		nullable(update.llmInputFingerprint), nullable(update.llmImageSHA), e.nowISO())
	if err != nil {
		return false, err
	}
	// The board shows a schedule image the model approved.
	if (current.llmStatus == "schedule") != (normalizedAssetLLMStatus(update.llmStatus) == "schedule") {
		if err = sqlite.BumpRevisionTx(ctx, tx, e.nowISO()); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}
