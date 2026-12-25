package sqlite

import "slices"

// goneEventSQL holds for a YouTube event of the unaliased events table whose
// video is private or removed, the operator's availability correction
// included.
const goneEventSQL = `(source='youtube' AND stream_identity(COALESCE(url,'')) IN (SELECT stream_identity(v.url) FROM videos v
	WHERE v.source='youtube' AND COALESCE(v.manual_availability,v.availability) IN ('private','removed')))`

// preferWatchable leaves the events whose video is private or removed out of
// a merge's candidates while another candidate can be watched, so a broadcast
// taken down and set up again does not make its announcement ambiguous. Alone
// they stay candidates: an archive made private keeps its announcement.
func preferWatchable(candidates []mergeEvent) []mergeEvent {
	watchable := slices.DeleteFunc(slices.Clone(candidates), func(e mergeEvent) bool { return e.gone })
	if len(watchable) == 0 {
		return candidates
	}
	return watchable
}
