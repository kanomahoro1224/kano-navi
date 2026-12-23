package schedule

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// RunBacklog translates every owner whose current wording lacks a machine
// translation, in rounds of candidates read from the store, with several model
// calls in flight. It exists for the one-time pass after a history import: the
// translate step's own scan limit keeps a scheduled run small, so a backlog of
// thousands would take days one candidate at a time. Owners are queued as
// operator requests first (requested = 1), which is what lifts them above the
// step's lookback and lets a finished owner leave the candidate set.
func (t *Translator) RunBacklog(ctx context.Context, workers, chunk, max int, logf func(string, ...any)) (map[string]any, error) {
	if t == nil || t.e == nil || t.e.db == nil {
		return nil, ErrStore
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if workers < 1 {
		workers = 1
	}
	if chunk < 100 {
		chunk = 100
	}
	providers, reason, err := t.e.routeProviders(ctx, routeTranslate, "text")
	if err != nil {
		return nil, err
	}
	counts := map[string]any{
		"queued": 0, "rounds": 0,
		"attempted": 0, "success": 0, "skipped": 0, "failed": 0, "dropped": 0,
		"diagnostics": []any{},
	}
	if len(providers) == 0 {
		counts["disabled"], counts["reason"] = true, reason
		return counts, nil
	}
	queued, err := t.e.store.RequestMissingTranslations(ctx, "", "")
	if err != nil {
		return nil, err
	}
	counts["queued"] = queued
	logf("queued %d owners, translating with %d workers", queued, workers)

	// A cutoff before any stored wording makes the candidate query read the
	// whole history; the queued requests keep fresh work at the front.
	epoch := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	seen := map[string]struct{}{}
	started := time.Now()
	for {
		if err = ctx.Err(); err != nil {
			return counts, err
		}
		items, err := t.e.store.ListTranslationCandidates(ctx, epoch, chunk)
		if err != nil {
			return counts, err
		}
		fresh := make([]sqlite.TranslationCandidate, 0, len(items))
		for _, item := range items {
			if max > 0 && len(seen) >= max {
				break
			}
			key := item.OwnerType + "\x00" + item.OwnerID
			if _, queued := seen[key]; queued {
				continue
			}
			seen[key] = struct{}{}
			fresh = append(fresh, item)
		}
		if len(fresh) == 0 {
			break
		}
		counts["rounds"] = countOf(counts, "rounds") + 1
		round := countOf(counts, "rounds")
		result, passErr := t.translateWorkers(ctx, fresh, providers, workers, func(done int) {
			logf("round %d: %d/%d attempted, %d succeeded, %d failed, %.0f/min",
				round, done, len(fresh),
				countOf(counts, "success"), countOf(counts, "failed"),
				float64(countOf(counts, "attempted"))/time.Since(started).Minutes())
		})
		mergeTranslationCounts(counts, result)
		if passErr != nil {
			return counts, passErr
		}
		logf("round %d finished: %d attempted, %d succeeded, %d skipped, %d failed, %d dropped",
			round, countOf(counts, "attempted"), countOf(counts, "success"),
			countOf(counts, "skipped"), countOf(counts, "failed"), countOf(counts, "dropped"))
		if max > 0 && len(seen) >= max {
			break
		}
	}
	counts["elapsedSeconds"] = int(time.Since(started).Seconds())
	return counts, nil
}

// translationCountKeys are the outcome counters a pass merges.
var translationCountKeys = []string{"attempted", "success", "skipped", "failed", "dropped"}

// translateWorkers runs the step over one round with several calls in flight.
// A model failure only advances the queue; a store failure is retried twice
// and then counted, so one locked or malformed owner cannot stop the pass.
func (t *Translator) translateWorkers(ctx context.Context, items []sqlite.TranslationCandidate, providers []provider, workers int, progress func(done int)) (map[string]any, error) {
	out := map[string]any{
		"attempted": 0, "success": 0, "skipped": 0, "failed": 0, "dropped": 0,
		"diagnostics": []any{}, "errors": []any{},
	}
	var mu sync.Mutex
	var index int64 = -1
	completed := 0
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if ctx.Err() != nil {
					return
				}
				i := int(atomic.AddInt64(&index, 1))
				if i >= len(items) {
					return
				}
				item := items[i]
				local := map[string]any{}
				status, err := t.translate(ctx, item, providers, local)
				// A locked or busy store clears on its own; the same owner is
				// safe to translate again because the write is idempotent.
				for attempt := 0; err != nil && errors.Is(err, sqlite.ErrUnavailable) && attempt < 2; attempt++ {
					if sleepErr := t.e.sleep(ctx, time.Duration(attempt+1)*time.Second); sleepErr != nil {
						err = sleepErr
						break
					}
					local = map[string]any{}
					status, err = t.translate(ctx, item, providers, local)
				}
				mu.Lock()
				if status != "skipped" {
					out["attempted"] = countOf(out, "attempted") + 1
				}
				out[status] = countOf(out, status) + 1
				mergeDiagnostics(out, local)
				if err != nil {
					if entries, _ := out["errors"].([]any); len(entries) < 50 {
						out["errors"] = append(entries, map[string]any{
							"ownerType": item.OwnerType, "ownerId": item.OwnerID, "error": err.Error(),
						})
					}
				}
				completed++
				if progress != nil && completed%100 == 0 {
					progress(completed)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return out, ctxErr
	}
	// Owner-level failures are counted in the result; only cancellation ends
	// the pass early.
	return out, nil
}

// mergeTranslationCounts adds one round's outcomes to the pass totals.
func mergeTranslationCounts(dst, src map[string]any) {
	for _, key := range translationCountKeys {
		dst[key] = countOf(dst, key) + countOf(src, key)
	}
	mergeDiagnostics(dst, src)
	if failures, ok := src["errors"].([]any); ok && len(failures) > 0 {
		existing, _ := dst["errors"].([]any)
		if room := 50 - len(existing); room > 0 {
			if len(failures) > room {
				failures = failures[:room]
			}
			dst["errors"] = append(existing, failures...)
		}
	}
}

// mergeDiagnostics appends a round's diagnostics, bounded as the step does.
func mergeDiagnostics(dst, src map[string]any) {
	entries, ok := src["diagnostics"].([]any)
	if !ok || len(entries) == 0 {
		return
	}
	const limit = 600
	existing, _ := dst["diagnostics"].([]any)
	if len(existing) >= limit {
		return
	}
	if room := limit - len(existing); len(entries) > room {
		entries = entries[:room]
	}
	dst["diagnostics"] = append(existing, entries...)
}
