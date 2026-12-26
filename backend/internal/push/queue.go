package push

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// Queue signals waiters only after the SQLite transaction commits. The
// signal is a hint: a disconnected process recovers from SQLite alone.
type Queue struct {
	store   *sqlite.Store
	mu      sync.Mutex
	changed chan struct{}
}

func NewQueue(store *sqlite.Store) *Queue {
	return &Queue{store: store, changed: make(chan struct{})}
}

// Close releases long polls at shutdown. In-flight dispatches may still
// commit to SQLite, ready for readers in the next process.
func (q *Queue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.changed != nil {
		close(q.changed)
		q.changed = nil
	}
}

func WithQueue(queue *Queue) Option {
	return func(d *Dispatcher) { d.queue = queue }
}

// One publication per selected Update, shared across all devices. Only
// languages eligible for this pass are present (Japanese vs deferred posts).
type publication struct {
	Update
	Messages map[string]Notification
	// Older readers skip test rows because Messages is empty.
	TestDeviceID string `json:",omitempty"`
}

func publish(ctx context.Context, q *Queue, updates []Update, allow func(Update, string) bool, body func(Update, string) string) ([]publication, error) {
	items := make([]publication, len(updates))
	rows := make([]sqlite.PushEvent, len(updates))
	for i, update := range updates {
		id := rand.Text()
		// Bilibili live changes have no post or video row to catch a
		// collector retry. Keep the source ID out of the public payload.
		if update.Platform == "bilibili" && update.Category() == CategoryLive && update.ID != "" {
			id = fmt.Sprintf("%x", sha256.Sum256([]byte(update.Kind+"\x00"+update.ID)))
		}
		item := publication{Update: update, Messages: map[string]Notification{}}
		for _, locale := range []string{"zh", "zh-Hant", "ja", "en"} {
			if allow != nil && !allow(update, locale) {
				continue
			}
			title, detailText := wording(update, locale)
			if body != nil {
				detailText = body(update, locale)
			}
			item.Messages[locale] = Notification{
				Title: clip(title, 100), Body: clip(detailText, 300),
				Route: clip(routeFor(update), 32), URL: clip(update.URL, 512),
				Notify: notifyID(update), EventID: id,
			}
		}
		// Source identities and the translation set never leave the dispatcher.
		item.ID, item.Bodies = "", nil
		item.Platform, item.Kind = clip(item.Platform, 32), clip(item.Kind, 32)
		item.Title, item.Text = clip(item.Title, 300), clip(item.Text, 300)
		item.Author, item.URL = clip(item.Author, 100), clip(item.URL, 512)
		items[i] = item
		if q != nil {
			payload, err := json.Marshal(item)
			if err != nil {
				return items, err
			}
			rows[i] = sqlite.PushEvent{ID: id, Payload: payload}
		}
	}
	if q != nil {
		if err := q.store.AppendPushEvents(ctx, rows); err != nil {
			return items, err
		}
		fresh := false
		for i, row := range rows {
			if row.Seq == 0 {
				items[i].Messages = nil
				continue
			}
			fresh = true
			for lang, message := range items[i].Messages {
				message.Seq = row.Seq
				items[i].Messages[lang] = message
			}
		}
		if fresh {
			q.wake()
		}
	}
	return items, nil
}

func (q *Queue) wake() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.changed != nil {
		close(q.changed)
		q.changed = make(chan struct{})
	}
}

// TestAndroid enqueues a notification for one registered Android device,
// including devices that rely on polling and have no vendor token.
func (q *Queue) TestAndroid(ctx context.Context, deviceID string) error {
	payload, err := json.Marshal(publication{TestDeviceID: deviceID})
	if err != nil {
		return err
	}
	if err := q.store.AppendPushEvents(ctx, []sqlite.PushEvent{{ID: rand.Text(), Payload: payload}}); err != nil {
		return err
	}
	q.wake()
	return nil
}

// FCM requires string data values. Huawei and polling carry the same keys.
// A direct delivery's seq orders replacements, but never acknowledges a poll.
func (n Notification) data(category Category) map[string]string {
	return map[string]string{
		"event_id": n.EventID, "seq": strconv.FormatInt(n.Seq, 10),
		"category": string(category), "notifyId": strconv.Itoa(n.Notify),
		"title": n.Title, "body": n.Body, "route": n.Route, "url": n.URL,
	}
}

type PollResult struct {
	Seq      int64           `json:"seq"`
	Events   []PollEvent     `json:"events"`
	Resync   bool            `json:"resync"`
	Settings map[string]bool `json:"settings"`
}

type PollEvent struct {
	Update
	Data    map[string]string `json:"data"`
	EventID string            `json:"event_id"`
	Seq     int64             `json:"seq"`
}

func (q *Queue) Wait(ctx context.Context, deviceID string, since int64, hold time.Duration) (PollResult, error) {
	timer := time.NewTimer(hold)
	defer timer.Stop()
	for {
		// Subscribe before reading so an insert between SELECT and wait cannot
		// leave a reader asleep until the timeout.
		q.mu.Lock()
		changed := q.changed
		q.mu.Unlock()
		if changed == nil {
			return PollResult{}, context.Canceled
		}
		page, err := q.store.ReadPushEvents(ctx, deviceID, since)
		if err != nil {
			return PollResult{}, err
		}
		result := PollResult{
			Seq: page.Seq, Resync: page.Resync, Events: []PollEvent{},
			Settings: map[string]bool{"live": page.Device.NotifyLive, "video": page.Device.NotifyVideo, "post": page.Device.NotifyPost},
		}
		locale := normalizeLocale(page.Device.Locale)
		for _, row := range page.Events {
			var item publication
			if err := json.Unmarshal(row.Payload, &item); err != nil {
				return PollResult{}, err
			}
			if item.TestDeviceID != "" {
				if item.TestDeviceID == deviceID {
					for _, category := range []Category{CategoryPost, CategoryVideo, CategoryLive} {
						if accepts(page.Device, category) {
							message := androidTestNotification(locale)
							message.Seq, message.EventID = row.Seq, row.ID
							result.Events = append(result.Events, PollEvent{item.Update, message.data(category), row.ID, row.Seq})
							break
						}
					}
				}
				continue
			}
			message, ok := item.Messages[locale]
			if !ok || !accepts(page.Device, item.Category()) {
				continue
			}
			message.Seq, message.EventID = row.Seq, row.ID
			result.Events = append(result.Events, PollEvent{item.Update, message.data(item.Category()), row.ID, row.Seq})
		}
		if result.Seq != since || result.Resync {
			return result, nil
		}
		select {
		case <-ctx.Done():
			return PollResult{}, ctx.Err()
		case <-timer.C:
			return result, nil
		case <-changed:
		}
	}
}
