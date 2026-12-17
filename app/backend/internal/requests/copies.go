package requests

import (
	"context"
	"sort"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// A title's copies, told apart by the request line each one answers: the 4K
// copy, the own copy of a line the owner added and keeps as its own copy, or
// the plain copy every other line shares. A request is in the Library only
// when its own copy is, so a dub's copy does not answer a request for the
// original and the other way round.

// copyMain names the plain copy in CopiesOf.
const copyMain = "main"

// lineTarget is the copy a line asks for: "4k" for the 4K line, the line's
// id for a line kept as its own copy, else "" (the plain copy).
func lineTarget(id string, ownCopy bool) string {
	switch {
	case id == QualityFourK:
		return QualityFourK
	case ownCopy && ownLine(id):
		return id
	}
	return ""
}

// copyLine is the line Version v is the copy of. A Version a request added
// says so itself; one added before lines had copies of their own (or by
// hand) belongs to the line kept as its own copy whose Pick rules and
// folder it is on, else it is a plain copy.
func copyLine(v mediafiles.Version, own []QualityLine) string {
	switch {
	case v.FourK:
		return QualityFourK
	case v.AskLine != "":
		return v.AskLine
	}
	for _, l := range own {
		if l.PickRulesID == v.PickRulesID && l.LibraryFolderID == v.LibraryFolderID {
			return l.ID
		}
	}
	return ""
}

// ownCopyLines are the lines of kind kept as their own copy, as the
// Request settings say now.
func ownCopyLines(ctx context.Context, db querier, kind string) ([]QualityLine, error) {
	if kind != "movie" && kind != "show" {
		return nil, nil
	}
	set, err := ReadSettings(ctx, db)
	if err != nil {
		return nil, err
	}
	lines, err := qualityLines(ctx, db, set, kind)
	if err != nil {
		return nil, err
	}
	out := []QualityLine{}
	for _, l := range lines {
		if ownLine(l.ID) && l.Extra {
			out = append(out, l)
		}
	}
	return out, nil
}

// titleVersions are the title's Versions, the main one first.
func titleVersions(ctx context.Context, db querier, titleID int64) ([]mediafiles.Version, error) {
	return database.Select[mediafiles.Version](ctx, db, "versions", "title_id = ? ORDER BY is_main DESC, id", titleID)
}

// copyFor finds the title's Version holding the copy target asks for (see
// lineTarget), 0 when it has none. own are the lines kept as their own copy
// (ownCopyLines), read once by callers that look up many titles.
func copyFor(ctx context.Context, db querier, titleID int64, target string, own []QualityLine) (int64, error) {
	if target == QualityFourK {
		return copyOf(ctx, db, titleID, true)
	}
	vs, err := titleVersions(ctx, db, titleID)
	if err != nil {
		return 0, err
	}
	for _, v := range vs {
		if copyLine(v, own) == target {
			return v.ID, nil
		}
	}
	return 0, nil
}

// askCopy finds the Version holding the copy a line asks for, 0 when there
// is none.
func askCopy(ctx context.Context, db querier, titleID int64, kind, quality string, extra bool) (int64, error) {
	own, err := ownCopyLines(ctx, db, kind)
	if err != nil {
		return 0, err
	}
	return copyFor(ctx, db, titleID, lineTarget(quality, extra), own)
}

// askTarget is the copy ask a asks for: a 4K ask by its mark, whatever line
// it names.
func askTarget(a domain.Ask) string {
	if a.FourK {
		return QualityFourK
	}
	return lineTarget(a.Quality, a.QualityExtra)
}

// copyOfAsk finds the Version holding ask a's own copy, 0 when there is none.
func copyOfAsk(ctx context.Context, db querier, a domain.Ask) (int64, error) {
	if a.TitleID == nil {
		return 0, nil
	}
	own, err := ownCopyLines(ctx, db, a.Kind)
	if err != nil {
		return 0, err
	}
	return copyFor(ctx, db, *a.TitleID, askTarget(a), own)
}

// CopiesOf lists the request lines a title in the Library already has a
// copy for: "4k", the ids of lines kept as their own copy, and "main" for
// the plain copy the other lines share.
func CopiesOf(ctx context.Context, db querier, titleID int64, kind string) ([]string, error) {
	own, err := ownCopyLines(ctx, db, kind)
	if err != nil {
		return nil, err
	}
	vs, err := titleVersions(ctx, db, titleID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, v := range vs {
		l := copyLine(v, own)
		if l == "" {
			l = copyMain
		}
		seen[l] = true
	}
	out := make([]string, 0, len(seen))
	for l := range seen {
		out = append(out, l)
	}
	sort.Strings(out)
	return out, nil
}

// CopyStatus distinguishes a configured version from a playable one.
// A show with only some episodes in the Library is partially available.
type CopyStatus struct {
	Configured, Ready, Partial bool
	Ask                        *AskBrief
}
