package workflow

import (
	"context"

	"github.com/yexca/kano-navi/backend/internal/mediadownload"
)

// mediaResult is the media step's outcome. Images or video files a bound
// left queued, failed or missing at the source, and failed Works lookups
// make it partial; the next run continues with them. The video pass's
// counts are under videos.
func mediaResult(result mediadownload.Summary, videos mediadownload.VideoSummary, covers workCoverCounts) AttemptResult {
	status := "succeeded"
	if result.Failed > 0 || result.Missing > 0 || result.Remaining > 0 || covers.Failed > 0 ||
		videos.Failed > 0 || videos.Missing > 0 || videos.Remaining > 0 {
		status = "partial"
	}
	video := map[string]any{"attempted": videos.Attempted, "ready": videos.Ready, "missing": videos.Missing, "failed": videos.Failed, "remaining": videos.Remaining}
	if videos.Stopped != "" {
		video["stopped"] = videos.Stopped
	}
	counts := map[string]any{"attempted": result.Attempted, "ready": result.Ready, "unchanged": result.Unchanged, "missing": result.Missing, "failed": result.Failed, "measured": result.Measured, "resized": result.Resized, "remaining": result.Remaining, "works": covers.result(), "videos": video}
	if result.Stopped != "" {
		counts["stopped"] = result.Stopped
	}
	return AttemptResult{Status: status, Result: counts}
}

// mediaBounds are the media step's bounds with the operator's download size
// limits, which an override without one also takes. A video limit of 0
// downloads no video, so the queued files do not make the step partial.
func (s *SourceSteps) mediaBounds(ctx context.Context) (mediadownload.Bounds, mediadownload.VideoBounds, error) {
	bounds, videos := mediadownload.StepBounds, mediadownload.VideoStepBounds
	if s.MediaBounds != nil {
		bounds = *s.MediaBounds
	}
	if s.VideoBounds != nil {
		videos = *s.VideoBounds
	}
	if bounds.MaxBytes == 0 || videos.MaxBytes == 0 {
		settings, err := s.Store.SyncSettings(ctx)
		if err != nil {
			return bounds, videos, err
		}
		if bounds.MaxBytes == 0 {
			bounds.MaxBytes = settings.MediaMaxBytes()
		}
		if videos.MaxBytes == 0 {
			videos.MaxBytes = settings.MediaVideoMaxBytes()
		}
	}
	return bounds, videos, nil
}
