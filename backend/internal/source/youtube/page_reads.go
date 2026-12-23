package youtube

import (
	"context"
	"time"
)

// FormReadInterval is how long after one watch-page read an upcoming
// broadcast without a premiere verdict waits for the next. The Data API can
// report no length for a premiere before it ends, while its page often tells;
// a stream's page settles nothing until the broadcast is over, so without the
// wait every run would read it again.
const FormReadInterval = 6 * time.Hour

// recentFormReads copies the reads that still hold the next one back.
func recentFormReads(reads map[string]time.Time, now time.Time) map[string]time.Time {
	out := map[string]time.Time{}
	for id, at := range reads {
		if !at.After(now) && now.Sub(at) < FormReadInterval {
			out[id] = at
		}
	}
	return out
}

// pageReads spends one recent run's watch-page budget.
type pageReads struct {
	adapter *Adapter
	result  *Result
	// absent holds the IDs a Data API call left out.
	absent map[string]bool
	budget int
	// signIn is set once a page asks to sign in: YouTube's bot check then
	// covers this host, so no further page is requested this run.
	signIn bool
}

func (p *pageReads) open() bool { return p.budget > 0 && !p.signIn }

// read reads one watch page and records why it failed.
func (p *pageReads) read(ctx context.Context, id string) (Video, error) {
	p.budget--
	p.result.Requested++
	v, err := p.adapter.watch(ctx, id)
	if err == nil {
		return v, nil
	}
	// A page that tells who can watch the video is no error: a private or
	// members-only video is no reason to stop reading pages, and a sign-in page
	// of a video the API left out is private, not the bot check.
	if availability := FailedAvailability(err, p.absent[id]); availability != "" {
		p.result.Availability[id] = availability
		return v, err
	}
	p.result.Errors = append(p.result.Errors, safeError(err))
	p.signIn = safeError(err) == CodeLoginRequired
	return v, err
}

// settleForm asks the watch page of an upcoming broadcast whether it is a
// premiere when neither the Data API's answer v nor the stored video tells.
// Only the verdict is taken from the page; a page that fails or cannot tell
// leaves the answer as it is.
func (p *pageReads) settleForm(ctx context.Context, v, old Video, now time.Time) Video {
	if v.LiveStatus != LiveStatusUpcoming || v.PremiereKnown || old.PremiereKnown || !p.open() {
		return v
	}
	if _, waiting := p.result.FormReads[v.ID]; waiting {
		return v
	}
	p.result.FormReads[v.ID] = now.UTC()
	if page, err := p.read(ctx, v.ID); err == nil {
		v.Premiere, v.PremiereKnown = page.Premiere, page.PremiereKnown
	}
	return v
}
