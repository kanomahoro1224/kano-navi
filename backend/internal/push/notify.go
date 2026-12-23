package push

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// Category groups the update kinds a device can switch off independently. The
// App's three settings toggles map one-to-one onto these values.
type Category string

const (
	CategoryLive  Category = "live"
	CategoryVideo Category = "video"
	CategoryPost  Category = "post"
)

// Update is one normalized change worth notifying about. It carries text only:
// the wording per language is chosen here, and the platform's own markup never
// reaches the shade.
type Update struct {
	// ID ties a deferred post to its translations and identifies retries of
	// the same Bilibili live-room change.
	ID string
	// Platform is x, youtube or bilibili.
	Platform string
	// Kind is the BambinoStatus update kind, e.g. post, video, live_start.
	Kind string
	// Author is the display name shown before the action verb.
	Author string
	// Title is the video or stream title when the platform has one.
	Title string
	// Text is the post body, used when there is no title.
	Text string
	// URL is the original page, opened if the App cannot route the tap.
	URL string
	// Bodies holds translated bodies by locale, filled only for a deferred
	// post whose translation arrived after the Japanese notification.
	Bodies map[string]string
	// DurationSeconds is a finished stream's length; a live_end shows it as
	// the body. Zero while unknown.
	DurationSeconds int
}

// Category reports which switch governs this update.
func (u Update) Category() Category {
	switch u.Kind {
	case "live_schedule", "live_start", "live_end", "live_update":
		return CategoryLive
	case "video", "shorts":
		return CategoryVideo
	default:
		return CategoryPost
	}
}

// Dispatcher delivers updates to every registered device that accepts their
// category, in that device's language.
type Dispatcher struct {
	client *Client
	// web carries the same updates to browsers that subscribed through the
	// site. It is optional: a deployment with only Huawei push leaves it nil.
	web   *WebSender
	queue *Queue
	fcm   *FCM
	store *sqlite.Store
	// flushMu serializes pending flushes: the translate step and the ingest
	// catch-up can both fire, and a second runner would resend the same rows.
	flushMu sync.Mutex
}

// Option configures a Dispatcher without changing the Huawei call sites.
type Option func(*Dispatcher)

// WithWeb adds the browser transport beside Huawei Push Kit.
func WithWeb(sender *WebSender) Option {
	return func(d *Dispatcher) { d.web = sender }
}

// NewDispatcher returns nil when no transport is configured, so callers can
// hold the value without checking configuration at every update.
func NewDispatcher(client *Client, store *sqlite.Store, options ...Option) *Dispatcher {
	if store == nil {
		return nil
	}
	dispatcher := &Dispatcher{client: client, store: store}
	for _, option := range options {
		option(dispatcher)
	}
	if !client.Enabled() && !dispatcher.web.Enabled() && dispatcher.queue == nil && dispatcher.fcm == nil {
		return nil
	}
	return dispatcher
}

// maxFanout bounds how many notifications one ingest batch may produce. A
// first sync can carry dozens of updates at once; delivering each would fill
// the shade and burn the daily quota in one burst.
const maxFanout = 8

// pendingGrace bounds how long a post waits for its translation. The translate
// queue normally settles an ingested post within its run; a queue that is off
// or keeps failing must not hold the notification forever.
const pendingGrace = 10 * time.Minute

// Dispatch sends one notification per update, skipping devices whose switches
// exclude it. Failures are logged through the returned error; the caller must
// never let them fail the ingest itself.
func (d *Dispatcher) Dispatch(ctx context.Context, updates []Update) error {
	if d == nil || len(updates) == 0 {
		return nil
	}
	devices, err := d.store.PushDevices(ctx)
	if err != nil {
		return err
	}
	return d.deliver(ctx, devices, updates, nil, nil)
}

// DispatchPosts sends the batch to the devices. A post's wording can be
// translated, so it goes to the devices that read Japanese now and is
// remembered for every other language; the translate step flushes the
// remembered rows once it settles that wording. Everything else — a video's
// title, a live room's title — arrives in the platform's own words, so it is
// sent at once in every language instead of waiting for a translation that
// would never come.
func (d *Dispatcher) DispatchPosts(ctx context.Context, updates []Update) error {
	if d == nil || len(updates) == 0 {
		return nil
	}
	createdAt := sqlite.ISOTime(time.Now())
	items := make([]sqlite.PendingPush, 0, len(updates))
	for _, update := range updates {
		if update.Category() != CategoryPost {
			continue
		}
		items = append(items, sqlite.PendingPush{
			PostID:    strings.TrimSpace(update.ID),
			Platform:  update.Platform,
			Kind:      update.Kind,
			Author:    update.Author,
			Title:     update.Title,
			Text:      update.Text,
			URL:       update.URL,
			CreatedAt: createdAt,
		})
	}
	if len(items) == 0 {
		return d.Dispatch(ctx, updates)
	}
	log.Printf("kano-go: push posts deferred=%d immediate=%d", len(items), len(updates)-len(items))
	// The row is the only record of the post, so keep it even when no device
	// is registered yet; a device added before the translation settles still
	// receives the deferred notification. A failed write must not swallow the
	// Japanese notification that needs no translation.
	saveErr := d.store.SavePendingPushes(ctx, items)
	devices, err := d.store.PushDevices(ctx)
	if err != nil {
		return err
	}
	// Commit all immediate updates in one pass. A slow Japanese post send
	// must not hold a live alert or video back from the polling queue.
	sendErr := d.deliver(ctx, devices, updates, func(u Update, locale string) bool {
		return u.Category() != CategoryPost || locale == "ja"
	}, nil)
	if saveErr != nil {
		return saveErr
	}
	return sendErr
}

// FlushPending notifies the non-Japanese devices of the posts whose
// translation settled, or whose grace period ran out. It leaves rows that are
// still waiting for the model, so the next translate run or catch-up tick
// retries them.
func (d *Dispatcher) FlushPending(ctx context.Context) error {
	if d == nil {
		return nil
	}
	d.flushMu.Lock()
	defer d.flushMu.Unlock()
	items, err := d.store.PendingPushes(ctx, time.Now(), pendingGrace, maxFanout)
	if err != nil {
		return err
	}
	ready := make([]sqlite.PendingPush, 0, len(items))
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if !item.Ready {
			continue
		}
		ready = append(ready, item)
		ids = append(ids, item.PostID)
	}
	if len(ready) == 0 {
		return nil
	}
	sets, err := d.store.PostTranslationSets(ctx, ids)
	if err != nil {
		return err
	}
	devices, err := d.store.PushDevices(ctx)
	if err != nil {
		return err
	}
	updates := make([]Update, 0, len(ready))
	for _, item := range ready {
		update := Update{
			ID:       item.PostID,
			Platform: item.Platform,
			Kind:     item.Kind,
			Author:   item.Author,
			Title:    item.Title,
			Text:     item.Text,
			URL:      item.URL,
			Bodies:   map[string]string{},
		}
		for locale, translation := range sets[item.PostID].Locales {
			update.Bodies[locale] = translation.Text
		}
		updates = append(updates, update)
	}
	// Japanese devices already hold these posts; only the deferred languages
	// are sent now.
	log.Printf("kano-go: push flush rows=%d pending=%d", len(ready), len(items))
	sendErr := d.deliver(ctx, devices, updates, func(_ Update, locale string) bool { return locale != "ja" }, translatedBody)
	// A failed send is not retried: a later flush would deliver the same post
	// twice to any device the first attempt reached.
	_ = d.store.DeletePendingPushes(ctx, ids)
	return sendErr
}

// deliver groups the accepted devices by language and sends one notification
// per language. allow narrows which languages receive this pass; body
// overrides the second line, which deferred posts fill from their translation.
func (d *Dispatcher) deliver(ctx context.Context, devices []sqlite.PushDevice, updates []Update, allow func(Update, string) bool, body func(Update, string) string) error {
	if len(updates) == 0 {
		return nil
	}
	var failures []string
	// Browsers are read once per dispatch, like devices, so a batch of updates
	// does not query the table again for each one.
	var subs []sqlite.WebPushSubscription
	if d.web.Enabled() {
		loaded, err := d.store.WebPushSubscriptions(ctx)
		if err != nil {
			failures = append(failures, err.Error())
		}
		subs = loaded
	}
	if len(devices) == 0 && len(subs) == 0 && d.queue == nil && len(failures) == 0 {
		log.Printf("kano-go: push skipped: no registered device or browser")
		return nil
	}
	// One row per author and category: a creator publishing three posts in a
	// minute should produce one shade entry, not three.
	selected := dedupeByAuthor(updates, maxFanout)
	log.Printf("kano-go: push dispatch updates=%d selected=%d devices=%d browsers=%d kit=%t", len(updates), len(selected), len(devices), len(subs), d.client.Enabled())
	var stale []string
	// Persist the entire batch before the first network call. A slow vendor
	// cannot prevent later items from reaching the polling channel.
	publications, err := publish(ctx, d.queue, selected, allow, body)
	if err != nil {
		failures = append(failures, err.Error())
	}
	sent := 0
	started := time.Now()
	for i, update := range selected {
		if publications[i].Messages == nil {
			continue // The collector retried a previously published live event.
		}
		category := update.Category()
		type targets struct{ harmony, hms, fcm []string }
		byLocale := map[string]*targets{}
		for _, device := range devices {
			if !accepts(device, category) {
				continue
			}
			locale := normalizeLocale(device.Locale)
			if _, ok := publications[i].Messages[locale]; !ok {
				continue
			}
			group := byLocale[locale]
			if group == nil {
				group = &targets{}
				byLocale[locale] = group
			}
			if device.Platform == "android" {
				if device.Token != "" {
					group.hms = append(group.hms, device.Token)
				}
				if device.FCMToken != "" {
					group.fcm = append(group.fcm, device.FCMToken)
				}
			} else {
				group.harmony = append(group.harmony, device.Token)
			}
		}
		for locale, group := range byLocale {
			message := publications[i].Messages[locale]
			if d.client.Enabled() {
				for index, tokens := range [][]string{group.harmony, group.hms} {
					if len(tokens) == 0 {
						continue
					}
					if index == 1 {
						message.androidCategory = category
					}
					rejected, sendErr := d.client.Send(ctx, message, tokens)
					stale = append(stale, rejected...)
					if sendErr != nil {
						failures = append(failures, sendErr.Error())
					} else {
						sent++
						log.Printf("kano-go: push kit sent kind=%s category=%s locale=%s targets=%d stale=%d title=%q body=%q", update.Kind, category, locale, len(tokens), len(rejected), message.Title, message.Body)
					}
				}
			}
			expired, sendErr := d.fcm.send(ctx, message.data(category), group.fcm)
			if sendErr != nil {
				failures = append(failures, sendErr.Error())
			}
			for _, token := range expired {
				if err := d.store.ClearFCMToken(ctx, token); err != nil {
					failures = append(failures, err.Error())
				}
			}
		}
		if len(subs) > 0 {
			if webErr := d.deliverWeb(ctx, subs, update, allow, body); webErr != nil {
				failures = append(failures, webErr.Error())
			}
		}
	}
	if len(stale) > 0 {
		_ = d.store.DeletePushDevices(ctx, stale)
		log.Printf("kano-go: push kit dropped %d unregistered token(s)", len(stale))
	}
	log.Printf("kano-go: push done batches=%d stale=%d failures=%d took_ms=%d", sent, len(stale), len(failures), time.Since(started).Milliseconds())
	if len(failures) > 0 {
		return fmt.Errorf("push dispatch: %s", failures[0])
	}
	return nil
}

// maxWebPushFailures is how many consecutive transport failures retire a
// browser. 404 and 410 delete the row at once; this limit covers a push
// service that keeps failing without saying the subscription is gone.
const maxWebPushFailures = 10

// webPushConcurrency bounds how many browsers are addressed at once. A large
// fanout must not hold the ingest for one slow push service.
const webPushConcurrency = 4

// endpointHost names a browser's push service without logging the endpoint
// itself: that URL is a capability, so only its host is safe to print.
func endpointHost(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "-"
	}
	return parsed.Host
}

// deliverWeb sends one update to every browser that accepts its category, in
// that browser's language. A gone subscription is retired; a failed one is
// counted and retried by a later update.
func (d *Dispatcher) deliverWeb(ctx context.Context, subs []sqlite.WebPushSubscription, update Update, allow func(Update, string) bool, body func(Update, string) string) error {
	category := update.Category()
	byLocale := map[string][]sqlite.WebPushSubscription{}
	for _, sub := range subs {
		if !acceptsWeb(sub, category) {
			continue
		}
		locale := normalizeLocale(sub.Locale)
		if allow != nil && !allow(update, locale) {
			continue
		}
		byLocale[locale] = append(byLocale[locale], sub)
	}
	if len(byLocale) == 0 {
		log.Printf("kano-go: web push skipped kind=%s category=%s: no browser accepts it", update.Kind, category)
		return nil
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var stale []string
	var firstErr error
	slots := make(chan struct{}, webPushConcurrency)
	for locale, group := range byLocale {
		title, detailText := wording(update, locale)
		if body != nil {
			detailText = body(update, locale)
		}
		payload := WebPayload{Title: title, Body: detailText, URL: update.URL, Tag: string(category)}
		for _, sub := range group {
			wg.Add(1)
			slots <- struct{}{}
			go func(sub sqlite.WebPushSubscription) {
				defer wg.Done()
				defer func() { <-slots }()
				sendErr := d.web.Send(ctx, sub, payload)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case errors.Is(sendErr, ErrWebPushGone):
					stale = append(stale, sub.Endpoint)
					log.Printf("kano-go: web push gone kind=%s category=%s locale=%s host=%s title=%q body=%q", update.Kind, category, locale, endpointHost(sub.Endpoint), payload.Title, payload.Body)
				case sendErr != nil:
					_ = d.store.RecordWebPushFailure(ctx, sub.Endpoint, maxWebPushFailures)
					if firstErr == nil {
						firstErr = sendErr
					}
					log.Printf("kano-go: web push failed kind=%s category=%s locale=%s host=%s title=%q body=%q err=%v", update.Kind, category, locale, endpointHost(sub.Endpoint), payload.Title, payload.Body, sendErr)
				default:
					_ = d.store.ClearWebPushFailures(ctx, sub.Endpoint)
					log.Printf("kano-go: web push sent kind=%s category=%s locale=%s host=%s title=%q body=%q", update.Kind, category, locale, endpointHost(sub.Endpoint), payload.Title, payload.Body)
				}
			}(sub)
		}
	}
	wg.Wait()
	for _, endpoint := range stale {
		_ = d.store.DeleteWebPushSubscription(ctx, endpoint)
	}
	return firstErr
}

// translatedBody picks the deferred notification's second line. Traditional
// Chinese readers receive the Simplified translation, which is the only
// Chinese body the machine step produces; a missing or failed translation
// falls back to the post's own wording.
func translatedBody(update Update, locale string) string {
	// A finished stream's body is its length, never a translation.
	if update.Kind == "live_end" {
		return liveEndDetail(update, locale)
	}
	// The wordings use zh for Simplified and zh-Hant for Traditional; the
	// machine step stores one Chinese body under zh-CN.
	target := locale
	if target == "zh" || target == "zh-Hant" {
		target = "zh-CN"
	}
	if text := strings.TrimSpace(update.Bodies[target]); text != "" {
		return oneLine(text, 120)
	}
	if detailText := detail(update, locale); detailText != "" {
		return detailText
	}
	return fallbackDetail(update.Kind, locale)
}

// accepts applies a device's master switch and its category switch.
func accepts(device sqlite.PushDevice, category Category) bool {
	if !device.Enabled {
		return false
	}
	switch category {
	case CategoryLive:
		return device.NotifyLive
	case CategoryVideo:
		return device.NotifyVideo
	default:
		return device.NotifyPost
	}
}

// dedupeByAuthor keeps the newest update per creator and category, then caps
// the batch.
func dedupeByAuthor(updates []Update, limit int) []Update {
	seen := map[string]bool{}
	selected := make([]Update, 0, limit)
	for _, update := range updates {
		key := update.Platform + "\x1f" + update.Author + "\x1f" + string(update.Category())
		if seen[key] {
			continue
		}
		seen[key] = true
		selected = append(selected, update)
		if len(selected) >= limit {
			break
		}
	}
	return selected
}

// routeFor picks the App screen: live events belong to the recent feed, while
// posts and uploads open the dynamic wall on the platform's own tab. The App
// reads "feed:<platform>" and switches both the tab and the platform.
func routeFor(update Update) string {
	if update.Category() == CategoryLive {
		return "recent"
	}
	platform := strings.ToLower(strings.TrimSpace(update.Platform))
	// BambinoStatus calls the platform twitter; the App's tab id is x.
	if platform == "twitter" {
		platform = "x"
	}
	if platform == "" {
		return "feed"
	}
	return "feed:" + platform
}

// notifyID is stable per creator and category, so a new update replaces the
// previous entry from the same creator instead of stacking.
func notifyID(update Update) int {
	digest := fnv.New32a()
	_, _ = digest.Write([]byte(update.Platform + "\x1f" + update.Author + "\x1f" + string(update.Category())))
	return int(digest.Sum32() & 0x7FFFFFFF)
}

// normalizeLocale maps the App's locale strings onto the three wordings this
// service maintains.
func normalizeLocale(locale string) string {
	locale = strings.ToLower(strings.TrimSpace(locale))
	switch {
	case strings.HasPrefix(locale, "ja"):
		return "ja"
	case strings.HasPrefix(locale, "zh-hant"), strings.HasPrefix(locale, "zh-tw"), strings.HasPrefix(locale, "zh-hk"):
		return "zh-Hant"
	case strings.HasPrefix(locale, "zh"):
		return "zh"
	default:
		return "en"
	}
}
