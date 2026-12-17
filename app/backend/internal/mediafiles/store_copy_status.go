package mediafiles

import (
	"context"
	"encoding/json"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
)

type batchLookupKey struct{}

// WithBatchLookup tells native lookup handlers that the caller loads library
// and request state in bulk after the usual visibility checks.
func WithBatchLookup(ctx context.Context) context.Context {
	return context.WithValue(ctx, batchLookupKey{}, true)
}

func BatchLookup(ctx context.Context) bool {
	batch, _ := ctx.Value(batchLookupKey{}).(bool)
	return batch
}

// CopyLookup keeps alternate show IDs so a TVDB-only request still matches.
type CopyLookup struct {
	Kind, TMDB, TVDB, TVMaze, IMDb string
}

const lookupKeys = `WITH wanted AS (
 SELECT key AS idx, value->>'Kind' AS kind, value->>'TMDB' AS tmdb,
 value->>'TVDB' AS tvdb, value->>'TVMaze' AS tvmaze, value->>'IMDb' AS imdb
 FROM json_each(?) WHERE value->>'TMDB' != ''
) `

// Keep each provider lookup on its expression index. A single OR across
// providers can scan every title for each search result. UNION removes
// duplicate matches when a show has several provider IDs.
const copyFilesSQL = lookupKeys + `, matches AS (
 SELECT w.idx,x.id FROM wanted w CROSS JOIN titles x INDEXED BY titles_tmdb
 WHERE x.kind=w.kind AND x.state!='removed' AND json_extract(x.source_ids,'$.tmdb')=w.tmdb
 UNION
 SELECT w.idx,x.id FROM wanted w CROSS JOIN titles x INDEXED BY titles_tvdb
 WHERE w.kind='show' AND w.tvdb!='' AND x.kind='show' AND x.state!='removed' AND json_extract(x.source_ids,'$.tvdb')=w.tvdb
 UNION
 SELECT w.idx,x.id FROM wanted w CROSS JOIN titles x INDEXED BY titles_tvmaze
 WHERE w.kind='show' AND w.tvmaze!='' AND x.kind='show' AND x.state!='removed' AND json_extract(x.source_ids,'$.tvmaze')=w.tvmaze
 UNION
 SELECT w.idx,x.id FROM wanted w CROSS JOIN titles x INDEXED BY titles_imdb
 WHERE w.kind='show' AND w.imdb!='' AND x.kind='show' AND x.state!='removed' AND json_extract(x.source_ids,'$.imdb')=w.imdb
)
 SELECT m.idx,v.four_k,v.ask_line,v.pick_rules_id,v.library_folder_id,
 count(CASE WHEN f.id IS NOT NULL OR s.state NOT IN ('not_out_yet','removed','rejected') THEN 1 END),count(f.id)
 FROM matches m CROSS JOIN versions v ON v.title_id=m.id
 LEFT JOIN slots s ON s.version_id=v.id AND s.state!='removed'
 AND EXISTS (SELECT 1 FROM items i WHERE i.id=s.item_id AND i.dropped_at IS NULL)
 LEFT JOIN files f ON f.id=s.file_id AND f.state='present' AND f.role='main'
 GROUP BY m.idx,v.id`

type VersionFiles struct {
	Index        int
	Version      Version
	Total, Ready int
}

// LookupVersionFiles returns file counts per version, indexed by input position.
func LookupVersionFiles(ctx context.Context, db database.Lister, keys []CopyLookup) ([]VersionFiles, error) {
	data, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, copyFilesSQL, string(data))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VersionFiles
	for rows.Next() {
		var f VersionFiles
		v := &f.Version
		if err := rows.Scan(&f.Index, &v.FourK, &v.AskLine, &v.PickRulesID, &v.LibraryFolderID, &f.Total, &f.Ready); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
