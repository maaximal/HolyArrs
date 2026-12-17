package mediafiles

import (
	"database/sql"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
)

func TestLookupVersionFiles(t *testing.T) {
	s, _ := openTest(t, database.Options{})
	title, _, file, slot := addMovieCopy(t, s, "Sample", "hevc", "complete", false)
	show := seedSlot(t, s, "show", "Show", "active", SlotNotOutYet)
	change := func(q string, args ...any) {
		t.Helper()
		if err := s.Write(t.Context(), func(tx *sql.Tx) error { _, err := tx.Exec(q, args...); return err }); err != nil {
			t.Fatal(err)
		}
	}
	change(`UPDATE titles SET source_ids='{"tmdb":"1","tvdb":"2"}' WHERE id IN (?,?)`, title.ID, show.Title.ID)
	keys := []CopyLookup{{Kind: "movie", TMDB: "1"}, {Kind: "show", TMDB: "1", TVDB: "2"}, {Kind: "show", TMDB: "3", TVDB: "2"}}
	check := func(ready, total int) {
		t.Helper()
		rows, err := LookupVersionFiles(t.Context(), s.Read(), keys)
		if err != nil || len(rows) != 3 {
			t.Fatalf("copies: %+v %v", rows, err)
		}
		for _, r := range rows {
			if r.Index == 0 {
				if r.Ready != ready || r.Total != 1 {
					t.Errorf("movie: %+v", r)
				}
			} else if r.Total != total || r.Ready != 0 {
				t.Errorf("show: %+v", r)
			}
		}
	}
	check(1, 0)
	change("UPDATE files SET state='missing' WHERE id=?", file.ID)
	check(0, 0)
	change("UPDATE files SET state='present' WHERE id=?", file.ID)
	change("UPDATE slots SET state='searching' WHERE id=?", slot.ID)
	for _, state := range []string{"removed", "rejected", "wanted"} {
		change("UPDATE slots SET state=? WHERE id=?", state, show.Slot.ID)
		if state == "wanted" {
			check(1, 1)
		} else {
			check(1, 0)
		}
	}
	change("UPDATE items SET dropped_at=? WHERE id=?", "2026-01-01T00:00:00Z", show.Item.ID)
	check(1, 0)
}
