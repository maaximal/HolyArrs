package requests

import (
	"context"
	"encoding/json"
	"time"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

type CopyLookup = mediafiles.CopyLookup

func LookupIDs(kind string, ids map[string]string) CopyLookup {
	return CopyLookup{Kind: kind, TMDB: ids["tmdb"], TVDB: ids["tvdb"], TVMaze: ids["tvmaze"], IMDb: ids["imdb"]}
}

func (v View) CopyLookup() CopyLookup {
	k := LookupIDs(v.Kind, v.sourceIDs)
	k.TMDB = v.TMDBID
	return k
}

type Copies struct {
	Plain, FourK CopyStatus
}

// Read each open candidate once. Joining every key to every open ask
// would multiply the cost by the page size.
const copyAsksSQL = `SELECT id,state,four_k,title_id,decided_at,kind,tmdb_id,source_ids
 FROM asks WHERE kind IN ('movie','show') AND state IN ('asked','approved')
 AND (four_k=1 OR quality_extra=0)
 ORDER BY state='asked' DESC,asked_at DESC,id DESC`

type providerID struct{ kind, provider, id string }

func providers(k CopyLookup) []providerID {
	ids := []providerID{{k.Kind, "tmdb", k.TMDB}}
	if k.Kind == "show" {
		ids = append(ids, providerID{k.Kind, "tvdb", k.TVDB}, providerID{k.Kind, "tvmaze", k.TVMaze}, providerID{k.Kind, "imdb", k.IMDb})
	}
	return ids
}

// CopyStatuses returns one result per input, in order. Load the quality rules
// before opening rows so a read snapshot never needs a second connection.
func (s *Service) CopyStatuses(ctx context.Context, keys []CopyLookup) ([]Copies, error) {
	out := make([]Copies, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	var err error
	db := s.Store.Reader(ctx)
	lines := map[string][]QualityLine{}
	for _, k := range keys {
		if _, ok := lines[k.Kind]; ok {
			continue
		}
		lines[k.Kind], err = ownCopyLines(ctx, db, k.Kind)
		if err != nil {
			return nil, err
		}
	}
	files, err := mediafiles.LookupVersionFiles(ctx, db, keys)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		i, v, total, ready := f.Index, f.Version, f.Total, f.Ready
		dst := &out[i].Plain
		switch copyLine(v, lines[keys[i].Kind]) {
		case QualityFourK:
			dst = &out[i].FourK
		case "":
		default:
			continue
		}
		dst.Configured = true
		if ready > 0 && (!dst.Ready || ready == total) {
			dst.Ready = true
			dst.Partial = keys[i].Kind == "show" && ready < total
		}
	}
	wanted := make(map[providerID][]int)
	for i, k := range keys {
		if k.TMDB == "" {
			continue
		}
		for _, id := range providers(k) {
			if id.id != "" {
				wanted[id] = append(wanted[id], i)
			}
		}
	}
	asks, err := db.QueryContext(ctx, copyAsksSQL)
	if err != nil {
		return nil, err
	}
	defer asks.Close()
	var matched []domain.Ask
	var indexes [][]int
	for asks.Next() {
		var v domain.Ask
		var decided *string
		var raw string
		if err := asks.Scan(&v.ID, &v.State, &v.FourK, &v.TitleID, &decided, &v.Kind, &v.TMDBID, &raw); err != nil {
			return nil, err
		}
		var ids map[string]string
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			return nil, err
		}
		k := LookupIDs(v.Kind, ids)
		var hits []int
		if v.TMDBID != k.TMDB {
			hits = append(hits, wanted[providerID{v.Kind, "tmdb", v.TMDBID}]...)
		}
		for _, id := range providers(k) {
			hits = append(hits, wanted[id]...)
		}
		if len(hits) == 0 {
			continue
		}
		if decided != nil {
			at, err := time.Parse(time.RFC3339Nano, *decided)
			if err != nil {
				return nil, err
			}
			v.DecidedAt = &at
		}
		matched = append(matched, v)
		indexes = append(indexes, hits)
	}
	if err := asks.Err(); err != nil {
		return nil, err
	}
	titles, err := batchApprovedTitleStates(ctx, db, matched)
	if err != nil {
		return nil, err
	}
	now := s.now()
	for j, a := range matched {
		v := View{ID: a.ID, State: a.State, FourK: a.FourK, TitleID: a.TitleID, DecidedAt: a.DecidedAt}
		v.setAddState(now, v.TitleID != nil && titles[*v.TitleID] == "removed")
		if v.Failed() {
			continue
		}
		for _, i := range indexes[j] {
			dst := &out[i].Plain
			if v.FourK {
				dst = &out[i].FourK
			}
			if dst.Ask == nil {
				dst.Ask = &AskBrief{ID: v.ID, State: v.State}
			}
		}
	}
	return out, nil
}
