package sqlite

import (
	"strings"
	"testing"
)

// watchPage stores the video a YouTube event of add links, with its recorded and
// its corrected availability ("" for none).
func (f *mergeFixture) watchPage(event, availability, manual string) {
	f.t.Helper()
	id := strings.Repeat(strings.ToUpper(event[len(event)-1:]), 11)
	f.exec(`INSERT INTO videos(id,source,title,url,kind,availability,manual_availability) VALUES(?,'youtube',?,?,'stream',NULLIF(?,''),NULLIF(?,''))`,
		id, id, "https://www.youtube.com/watch?v="+id, availability, manual)
}

// A waiting room that went on air by mistake and was made private does not
// keep the announcement from the stream that really started, by any rule that
// merges into YouTube events.
func TestAPrivateBroadcastYieldsToTheWatchableOne(t *testing.T) {
	f := newMergeFixture(t)
	// Rule B, a notice of the stream that started seconds later.
	f.add("n1", "x", "21時半スタート", "2026-10-25", "21:30", "stream")
	f.add("ya", "youtube", "カウントダウン", "2026-10-25", "21:29:17", "stream")
	f.add("yb", "youtube", "後半戦", "2026-10-25", "21:29:34", "stream")
	f.watchPage("ya", "private", "")
	f.watchPage("yb", "public", "")
	// Rule E, the Bilibili side of a simulcast.
	f.add("n2", "bilibili", "直播", "2026-10-26", "20:00", "stream", `platform='bilibili'`, `platforms='["bilibili"]'`, `platforms_inferred=1`)
	f.add("yc", "youtube", "歌枠", "2026-10-26", "20:00", "stream")
	f.add("yd", "youtube", "歌枠", "2026-10-26", "20:10", "stream")
	f.watchPage("yc", "removed", "")
	f.watchPage("yd", "", "")
	// Rule A, a schedule line titled like both rooms.
	f.add("n3", "x", "カウントダウン", "2026-10-27", "", "stream")
	f.add("ye", "youtube", "カウントダウン", "2026-10-27", "21:29", "stream")
	f.add("yf", "youtube", "カウントダウン", "2026-10-27", "23:30", "stream")
	f.watchPage("ye", "private", "")
	f.watchPage("yf", "public", "")
	// The operator's correction decides: neither is gone.
	f.add("n4", "x", "雑談", "2026-10-28", "20:00", "stream")
	f.add("yg", "youtube", "雑談", "2026-10-28", "20:00", "stream")
	f.add("yh", "youtube", "雑談", "2026-10-28", "20:10", "stream")
	f.watchPage("yg", "private", "public")
	f.watchPage("yh", "public", "")
	counts := f.reconcile()
	f.expect(map[string]string{
		"n1": "yb|rule|rule_b:youtube_start",
		"n2": "yd|rule|rule_e:simulcast",
		"n3": "yf|rule|rule_a:title",
		"n4": unmerged,
		"ya": unmerged, "yc": unmerged, "ye": unmerged,
	})
	if counts.Ambiguous != 1 {
		t.Errorf("counts=%+v", counts)
	}
}

// An archive made private after it aired keeps the announcement merged into
// it, so the day does not list the stream twice.
func TestAPrivateArchiveKeepsItsAnnouncement(t *testing.T) {
	f := newMergeFixture(t)
	f.add("n1", "x", "歌います", "2026-10-23", "20:00", "stream")
	f.add("ya", "youtube", "歌枠", "2026-10-23", "20:01", "stream")
	f.watchPage("ya", "public", "")
	merged := map[string]string{"n1": "ya|rule|rule_b:youtube_start"}
	f.reconcile()
	f.expect(merged)
	f.exec(`UPDATE videos SET availability='private'`)
	if counts := f.reconcile(); counts.Changed() {
		t.Errorf("counts=%+v", counts)
	}
	f.expect(merged)
}
