package requests

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/library"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// ownCopyRig is a Library with a movie folder for originals and one for
// dubs (and show folders for showRig), and a Dub line the owner added on
// its own Pick rules and folder, kept as its own copy when own is set.
type ownCopyRig struct {
	*rig
	mainMovies, dubMovies, dubShows, plain, dub int64
}

func newOwnCopyRig(t *testing.T, shows, own bool) ownCopyRig {
	t.Helper()
	r := newRig(t)
	if shows {
		r = showRig(t)
	}
	ctx := context.Background()
	o := ownCopyRig{rig: r}
	if err := r.st.Read().QueryRow("SELECT id FROM library_folders WHERE kind = 'movie' ORDER BY id LIMIT 1").Scan(&o.mainMovies); err != nil {
		t.Fatal(err)
	}
	dub, err := library.AddFolder(ctx, r.st, library.FolderInput{Path: t.TempDir(), Kind: "movie", Label: "Dubs"}, nil, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	o.dubMovies = dub.ID
	if shows {
		dubs, err := library.AddFolder(ctx, r.st, library.FolderInput{Path: t.TempDir(), Kind: "show", Label: "Dubbed shows"}, nil, domain.System)
		if err != nil {
			t.Fatal(err)
		}
		o.dubShows = dubs.ID
	}
	o.plain = rulesID(t, r, mediafiles.GoodEverydayName)
	o.dub = rulesID(t, r, mediafiles.BestName)
	set, err := ReadSettings(ctx, r.st.Read())
	if err != nil {
		t.Fatal(err)
	}
	set.LibraryFolderID, set.PickRulesID, set.ShowPickRulesID = o.mainMovies, o.plain, o.plain
	set.Qualities.Movie = []QualityLine{{ID: QualityStandard, Name: "Original"}, {ID: "own-dub", Name: "Dub", PickRulesID: o.dub, FolderID: o.dubMovies, OwnCopy: own}}
	set.Qualities.Show = []QualityLine{{ID: QualityStandard, Name: "Original"}, {ID: "own-dub", Name: "Dub", PickRulesID: o.dub, FolderID: o.dubShows, OwnCopy: own}}
	if err := SaveSettings(ctx, r.st, set, domain.System); err != nil {
		t.Fatal(err)
	}
	return o
}

func askLineOf(t *testing.T, r *rig, versionID int64) string {
	t.Helper()
	var line string
	if err := r.st.Read().QueryRow("SELECT ask_line FROM versions WHERE id = ?", versionID).Scan(&line); err != nil {
		t.Fatal(err)
	}
	return line
}

// A line kept as its own copy reads back as set and is offered as one: its
// own folder and Pick rules, a copy apart from the main one.
func TestOwnCopyLineIsStoredWithItsFolder(t *testing.T) {
	o := newOwnCopyRig(t, false, true)
	ctx := context.Background()
	set, _ := ReadSettings(ctx, o.st.Read())
	ls, err := qualityLines(ctx, o.st.Read(), set, "movie")
	if err != nil {
		t.Fatal(err)
	}
	dub, ok := lineByID(ls, "own-dub")
	if !ok || !dub.Extra || !dub.OwnCopy || dub.FolderID != o.dubMovies || dub.LibraryFolderID != o.dubMovies || dub.PickRulesID != o.dub {
		t.Fatalf("Dub line %+v", dub)
	}
	if orig, _ := lineByID(ls, QualityStandard); orig.Extra || orig.LibraryFolderID != o.mainMovies {
		t.Fatalf("original line %+v", orig)
	}
	// Its folder removed later: the line goes to the request folder again.
	pinExec(t, o.rig, "DELETE FROM library_folders WHERE id = ?", o.dubMovies)
	ls, _ = qualityLines(ctx, o.st.Read(), set, "movie")
	if dub, _ := lineByID(ls, "own-dub"); dub.LibraryFolderID != o.mainMovies {
		t.Fatalf("folder gone %+v", dub)
	}
}

// A line's folder must be one of its kind.
func TestOwnLineFolderMustFitItsKind(t *testing.T) {
	o := newOwnCopyRig(t, true, true)
	ctx := context.Background()
	set, _ := ReadSettings(ctx, o.st.Read())
	set.Qualities.Movie[1].FolderID = o.dubShows
	if err := SaveSettings(ctx, o.st, set, domain.System); !errors.Is(err, library.ErrNotMovieFolder) {
		t.Fatalf("show folder on a movie line: %v", err)
	}
	set.Qualities.Movie[1].FolderID = 999999
	if err := SaveSettings(ctx, o.st, set, domain.System); !errors.Is(err, library.ErrNoFolder) {
		t.Fatalf("missing folder: %v", err)
	}
}

// Original and Dub asks for one movie are two asks. The Dub ask approved
// first adds the movie with its main copy as the dub, in the Dub folder;
// the Original ask approved then adds a plain copy in the request folder.
// Each line then finds its own copy in the Library.
func TestOwnCopyLineAndoriginalMakeTwoCopies(t *testing.T) {
	o := newOwnCopyRig(t, false, true)
	ctx := context.Background()
	orig, err := o.svc.AskQuality(ctx, o.ana, "900002", QualityStandard)
	if err != nil {
		t.Fatal(err)
	}
	dub, err := o.svc.AskQuality(ctx, o.ana, "900002", "own-dub")
	if err != nil {
		t.Fatal(err)
	}
	views, err := o.svc.Views(ctx, "a.id = ?", dub.Ask.ID)
	if err != nil || len(views) != 1 || !views[0].QualityExtra {
		t.Fatalf("separate copy missing on view: %+v %v", views, err)
	}
	if dub.Joined || dub.Ask.ID == orig.Ask.ID || !dub.Ask.QualityExtra || dub.Ask.FourK || dub.Ask.QualityName != "Dub" {
		t.Fatalf("Dub ask %+v", dub)
	}
	got, err := o.svc.Approve(ctx, dub.Ask.ID, o.luis, ApproveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tid := *got.TitleID
	cs := copies(t, o.rig, tid)
	if len(cs) != 1 || !cs[0].main || cs[0].fourK || cs[0].folder != o.dubMovies || cs[0].rules != o.dub || cs[0].label != "Dub" || askLineOf(t, o.rig, cs[0].id) != "own-dub" {
		t.Fatalf("after dub %+v", cs)
	}
	if _, err := o.svc.Approve(ctx, orig.Ask.ID, o.luis, ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	cs = copies(t, o.rig, tid)
	if len(cs) != 2 || cs[1].main || cs[1].folder != o.mainMovies || cs[1].rules != o.plain || cs[1].label != "Original" || askLineOf(t, o.rig, cs[1].id) != "" {
		t.Fatalf("after original %+v", cs)
	}
	if got, _ := CopiesOf(ctx, o.st.Read(), tid, "movie"); !slices.Equal(got, []string{"main", "own-dub"}) {
		t.Fatalf("copies %v", got)
	}
	pinExec(t, o.rig, "UPDATE asks SET state = 'available' WHERE title_id = ?", tid)
	var in *InLibraryError
	if _, err := o.svc.AskQuality(ctx, o.bo, "900002", "own-dub"); !errors.As(err, &in) {
		t.Fatalf("Dub again: %v", err)
	}
	if _, err := o.svc.AskQuality(ctx, o.bo, "900002", QualityStandard); !errors.As(err, &in) {
		t.Fatalf("original again: %v", err)
	}
}

// The case HolyArrs could not do before: a movie in the Library with only
// its main copy takes a Dub ask, and approving it adds a Dub Version beside
// the main one, in the Dub folder on the Dub Pick rules.
func TestOwnCopyLineOnAMovieInTheLibraryAddsItsVersion(t *testing.T) {
	o := newOwnCopyRig(t, false, true)
	ctx := context.Background()
	orig, err := o.svc.AskQuality(ctx, o.ana, "900003", QualityStandard)
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.svc.Approve(ctx, orig.Ask.ID, o.luis, ApproveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tid := *got.TitleID
	if cs := copies(t, o.rig, tid); len(cs) != 1 || cs[0].folder != o.mainMovies {
		t.Fatalf("original copy %+v", cs)
	}
	dub, err := o.svc.AskQuality(ctx, o.bo, "900003", "own-dub")
	if err != nil {
		t.Fatalf("Dub ask on an original movie: %v", err)
	}
	if _, err := o.svc.Approve(ctx, dub.Ask.ID, o.luis, ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	cs := copies(t, o.rig, tid)
	if len(cs) != 2 || !cs[0].main || cs[1].folder != o.dubMovies || cs[1].rules != o.dub || cs[1].label != "Dub" || askLineOf(t, o.rig, cs[1].id) != "own-dub" {
		t.Fatalf("copies %+v", cs)
	}
	if e := hasEvent(o.events(t), domain.EventVersionChanged); e == nil || !strings.Contains(e.Summary, "Dub") {
		t.Fatalf("event %+v", e)
	}
}

// A Version made before lines had copies of their own (by hand, or by a
// plugin) is the Dub copy when it is on the line's Pick rules and folder:
// a Dub ask finds it, and an Original ask on a movie that has only that
// copy adds a plain one.
func TestAnOlderVersionOnTheLinesRulesAndFolderIsItsCopy(t *testing.T) {
	o := newOwnCopyRig(t, false, true)
	ctx := context.Background()
	dub, err := o.svc.AskQuality(ctx, o.ana, "900005", "own-dub")
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.svc.Approve(ctx, dub.Ask.ID, o.luis, ApproveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tid := *got.TitleID
	pinExec(t, o.rig, "UPDATE versions SET ask_line = '', label = 'Main' WHERE title_id = ?", tid)
	pinExec(t, o.rig, "UPDATE asks SET state = 'available' WHERE id = ?", dub.Ask.ID)
	if got, _ := CopiesOf(ctx, o.st.Read(), tid, "movie"); !slices.Equal(got, []string{"own-dub"}) {
		t.Fatalf("copies %v", got)
	}
	var in *InLibraryError
	if _, err := o.svc.AskQuality(ctx, o.bo, "900005", "own-dub"); !errors.As(err, &in) {
		t.Fatalf("Dub again: %v", err)
	}
	orig, err := o.svc.AskQuality(ctx, o.bo, "900005", QualityStandard)
	if err != nil {
		t.Fatalf("original on a dub-only movie: %v", err)
	}
	if _, err := o.svc.Approve(ctx, orig.Ask.ID, o.luis, ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	if cs := copies(t, o.rig, tid); len(cs) != 2 || cs[1].folder != o.mainMovies || cs[1].label != "Original" {
		t.Fatalf("copies %+v", cs)
	}
}

// A line with a folder of its own but not kept as its own copy still asks
// for the main copy, now in its own folder instead of the request folder.
func TestOwnLineFolderWithoutOwnCopyPlacesTheMainCopy(t *testing.T) {
	o := newOwnCopyRig(t, false, false)
	ctx := context.Background()
	dub, err := o.svc.AskQuality(ctx, o.ana, "900002", "own-dub")
	if err != nil {
		t.Fatal(err)
	}
	if dub.Ask.QualityExtra {
		t.Fatalf("ask %+v", dub.Ask)
	}
	got, err := o.svc.Approve(ctx, dub.Ask.ID, o.luis, ApproveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cs := copies(t, o.rig, *got.TitleID)
	if len(cs) != 1 || cs[0].folder != o.dubMovies || cs[0].rules != o.dub || cs[0].label != "Main" || askLineOf(t, o.rig, cs[0].id) != "" {
		t.Fatalf("copies %+v", cs)
	}
	// The approver's own folder still wins.
	dub2, err := o.svc.AskQuality(ctx, o.ana, "900003", "own-dub")
	if err != nil {
		t.Fatal(err)
	}
	got, err = o.svc.Approve(ctx, dub2.Ask.ID, o.luis, ApproveOptions{LibraryFolderID: o.mainMovies})
	if err != nil {
		t.Fatal(err)
	}
	if cs := copies(t, o.rig, *got.TitleID); len(cs) != 1 || cs[0].folder != o.mainMovies {
		t.Fatalf("approver's folder %+v", cs)
	}
}

// Shows work the same way: a show in the Library with only its main copy
// takes a Dub ask, which adds a Dub Version in the Dub show folder.
func TestOwnCopyLineOnAShowInTheLibraryAddsItsVersion(t *testing.T) {
	o := newOwnCopyRig(t, true, true)
	ctx := context.Background()
	orig, err := o.svc.AskShowQuality(ctx, o.ana, "tmdb:100", nil, nil, false, QualityStandard)
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.svc.Approve(ctx, orig.Ask.ID, o.luis, ApproveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tid := *got.TitleID
	dub, err := o.svc.AskShowQuality(ctx, o.bo, "tmdb:100", nil, nil, false, "own-dub")
	if err != nil {
		t.Fatalf("Dub ask on an original show: %v", err)
	}
	if dub.Joined || !dub.Ask.QualityExtra {
		t.Fatalf("Dub ask %+v", dub)
	}
	if _, err := o.svc.Approve(ctx, dub.Ask.ID, o.luis, ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	cs := copies(t, o.rig, tid)
	if len(cs) != 2 || cs[1].folder != o.dubShows || cs[1].rules != o.dub || cs[1].label != "Dub" || askLineOf(t, o.rig, cs[1].id) != "own-dub" {
		t.Fatalf("copies %+v", cs)
	}
	if got, _ := CopiesOf(ctx, o.st.Read(), tid, "show"); !slices.Equal(got, []string{"main", "own-dub"}) {
		t.Fatalf("show copies %v", got)
	}
}

// A Dub ask on a movie whose main copy has its file is not ready until the
// Dub copy has one too.
func TestOwnCopyAskIsReadyOnlyWithItsOwnFile(t *testing.T) {
	o := newOwnCopyRig(t, false, true)
	ctx := context.Background()
	orig, err := o.svc.AskQuality(ctx, o.ana, "900003", QualityStandard)
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.svc.Approve(ctx, orig.Ask.ID, o.luis, ApproveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tid := *got.TitleID
	dub, err := o.svc.AskQuality(ctx, o.bo, "900003", "own-dub")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.svc.Approve(ctx, dub.Ask.ID, o.luis, ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	cs := copies(t, o.rig, tid)
	fillCopy(t, o.rig, cs[0].id, "in_library")
	if _, err := o.svc.CheckReady(ctx); err != nil {
		t.Fatal(err)
	}
	if a, _ := get(ctx, o.st.Read(), dub.Ask.ID); a.State != domain.AskApproved {
		t.Fatalf("Dub ask with only the original file: %s", a.State)
	}
	if a, _ := get(ctx, o.st.Read(), orig.Ask.ID); a.State != domain.AskAvailable {
		t.Fatalf("original ask: %s", a.State)
	}
	fillCopy(t, o.rig, cs[1].id, "in_library")
	if _, err := o.svc.CheckReady(ctx); err != nil {
		t.Fatal(err)
	}
	if a, _ := get(ctx, o.st.Read(), dub.Ask.ID); a.State != domain.AskAvailable {
		t.Fatalf("Dub ask with its file: %s", a.State)
	}
}

// The approver may approve an ask as another line. A Dub ask approved as
// Original gets the plain copy in the request folder; an Original ask
// approved as Dub gets the Dub copy in the Dub folder. Turning an ask into
// a line someone already asked for is refused.
func TestApproverPicksAnotherLineForItsCopy(t *testing.T) {
	o := newOwnCopyRig(t, false, true)
	ctx := context.Background()
	dub, err := o.svc.AskQuality(ctx, o.ana, "900002", "own-dub")
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.svc.Approve(ctx, dub.Ask.ID, o.luis, ApproveOptions{Quality: QualityStandard})
	if err != nil {
		t.Fatal(err)
	}
	if got.Quality != QualityStandard || got.QualityExtra {
		t.Fatalf("approved as original %+v", got)
	}
	cs := copies(t, o.rig, *got.TitleID)
	if len(cs) != 1 || cs[0].folder != o.mainMovies || cs[0].rules != o.plain || askLineOf(t, o.rig, cs[0].id) != "" {
		t.Fatalf("original copy %+v", cs)
	}

	orig, err := o.svc.AskQuality(ctx, o.ana, "900003", QualityStandard)
	if err != nil {
		t.Fatal(err)
	}
	got, err = o.svc.Approve(ctx, orig.Ask.ID, o.luis, ApproveOptions{Quality: "own-dub"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Quality != "own-dub" || !got.QualityExtra {
		t.Fatalf("approved as dub %+v", got)
	}
	cs = copies(t, o.rig, *got.TitleID)
	if len(cs) != 1 || cs[0].folder != o.dubMovies || cs[0].rules != o.dub || askLineOf(t, o.rig, cs[0].id) != "own-dub" {
		t.Fatalf("Dub copy %+v", cs)
	}

	a, err := o.svc.AskQuality(ctx, o.ana, "900005", QualityStandard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.svc.AskQuality(ctx, o.bo, "900005", "own-dub"); err != nil {
		t.Fatal(err)
	}
	if _, err := o.svc.Approve(ctx, a.Ask.ID, o.luis, ApproveOptions{Quality: "own-dub"}); !errors.Is(err, ErrQualityTaken) {
		t.Fatalf("original approved as dub beside an open dub ask: %v", err)
	}
}

// A movie's open asks are told apart by copy: the plain ask is the main
// copy's only, and a waiting Dub ask is found by its line.
func TestOpenAsksAreToldApartByCopy(t *testing.T) {
	o := newOwnCopyRig(t, false, true)
	ctx := context.Background()
	if _, err := o.svc.AskQuality(ctx, o.ana, "900002", "own-dub"); err != nil {
		t.Fatal(err)
	}
	plain, err := OpenMovieAsk(ctx, o.st.Read(), "900002", o.ana.UserID, false)
	if err != nil || plain != nil {
		t.Fatalf("plain ask beside a dub one: %+v %v", plain, err)
	}
	lines, err := OpenMovieLineAsks(ctx, o.st.Read(), "900002", o.ana.UserID)
	if err != nil || lines["own-dub"] == nil || !lines["own-dub"].Mine {
		t.Fatalf("Dub ask: %+v %v", lines, err)
	}
	orig, err := o.svc.AskQuality(ctx, o.bo, "900002", QualityStandard)
	if err != nil {
		t.Fatal(err)
	}
	if plain, _ = OpenMovieAsk(ctx, o.st.Read(), "900002", o.ana.UserID, false); plain == nil || plain.ID != orig.Ask.ID || plain.Mine {
		t.Fatalf("plain ask %+v", plain)
	}
}

// A line kept as its own copy is told apart by its folder and Pick rules,
// so saving refuses one on the main copy's folder and rules, or on another
// such line's.
func TestOwnCopyLineNeedsAPlaceOfItsOwn(t *testing.T) {
	o := newOwnCopyRig(t, false, true)
	ctx := context.Background()
	set, _ := ReadSettings(ctx, o.st.Read())
	same := set
	same.Qualities.Movie = []QualityLine{{ID: QualityStandard}, {ID: "own-dub", Name: "Dub", PickRulesID: o.plain, OwnCopy: true}}
	if err := SaveSettings(ctx, o.st, same, domain.System); !errors.Is(err, ErrQualityOwnPlace) {
		t.Fatalf("on the main copy's folder and rules: %v", err)
	}
	twin := set
	twin.Qualities.Movie = append(append([]QualityLine{}, set.Qualities.Movie...), QualityLine{ID: "own-two", Name: "Two", PickRulesID: o.dub, FolderID: o.dubMovies, OwnCopy: true})
	if err := SaveSettings(ctx, o.st, twin, domain.System); !errors.Is(err, ErrQualityOwnPlace) {
		t.Fatalf("on another line's folder and rules: %v", err)
	}
	// On the main copy's rules but its own folder, or as the main copy, it is fine.
	ok := set
	ok.Qualities.Movie = []QualityLine{{ID: QualityStandard}, {ID: "own-dub", Name: "Dub", PickRulesID: o.plain, FolderID: o.dubMovies, OwnCopy: true}, {ID: "own-hd", Name: "HD", PickRulesID: o.plain}}
	if err := SaveSettings(ctx, o.st, ok, domain.System); err != nil {
		t.Fatalf("own folder: %v", err)
	}
}

// A plain copy added beside a 4K main copy keeps its Main HD label, whatever
// the main-copy line is called; beside a line's own copy it takes that name.
func TestPlainCopyBesideFourKKeepsMainHD(t *testing.T) {
	o := newOwnCopyRig(t, false, true)
	ctx := context.Background()
	uhd, err := o.svc.AskQuality(ctx, o.ana, "900002", QualityFourK)
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.svc.Approve(ctx, uhd.Ask.ID, o.luis, ApproveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := o.svc.AskQuality(ctx, o.bo, "900002", QualityStandard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.svc.Approve(ctx, plain.Ask.ID, o.luis, ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	if cs := copies(t, o.rig, *got.TitleID); len(cs) != 2 || !cs[0].fourK || cs[1].label != plainCopyLabel {
		t.Fatalf("copies %+v", cs)
	}
}

// A Standard copy added beside a line's own main copy is called Standard
// when the owner kept the built-in name, not Main HD (which reads as the main copy).
func TestPlainCopyBesideOwnMainIsCalledStandard(t *testing.T) {
	o := newOwnCopyRig(t, false, true)
	ctx := context.Background()
	saveQualities(t, o.rig, func(q *QualityLists) {
		for i := range q.Movie {
			if q.Movie[i].ID == QualityStandard {
				q.Movie[i].Name = ""
			}
		}
	})
	orig, err := o.svc.AskQuality(ctx, o.ana, "900002", QualityStandard)
	if err != nil {
		t.Fatal(err)
	}
	dub, err := o.svc.AskQuality(ctx, o.ana, "900002", "own-dub")
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.svc.Approve(ctx, dub.Ask.ID, o.luis, ApproveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.svc.Approve(ctx, orig.Ask.ID, o.luis, ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	if cs := copies(t, o.rig, *got.TitleID); len(cs) != 2 || cs[1].main || cs[1].label != "Standard" {
		t.Fatalf("copies %+v", cs)
	}
}
