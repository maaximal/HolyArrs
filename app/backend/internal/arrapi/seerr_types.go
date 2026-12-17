package arrapi

import "time"

type seerrUser struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	DisplayName  string `json:"displayName"`
	Email        string `json:"email"`
	PlexUsername string `json:"plexUsername"`
	UserType     int    `json:"userType"`
	Avatar       string `json:"avatar"`
	Permissions  *int   `json:"permissions,omitempty"`
}

type seerrMedia struct {
	ID       int                `json:"id"`
	TMDB     int                `json:"tmdbId"`
	Kind     string             `json:"mediaType"`
	Status   int                `json:"status"`
	Status4K int                `json:"status4k"`
	Requests []seerrRequestView `json:"requests"`
}

type seerrSeason struct {
	ID       int    `json:"id"`
	Number   int    `json:"seasonNumber"`
	Name     string `json:"name"`
	Episodes int    `json:"episodeCount"`
}

type seerrGenre struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type seerrExternal struct {
	IMDb string `json:"imdbId"`
	TVDB *int   `json:"tvdbId,omitempty"`
}

type seerrTitle struct {
	ID            int            `json:"id"`
	Kind          string         `json:"mediaType"`
	Overview      string         `json:"overview"`
	Language      string         `json:"originalLanguage"`
	Poster        string         `json:"posterPath"`
	Backdrop      string         `json:"backdropPath"`
	Score         float64        `json:"voteAverage"`
	Votes         int            `json:"voteCount"`
	GenreIDs      []int          `json:"genreIds"`
	Genres        []seerrGenre   `json:"genres"`
	Popularity    float64        `json:"popularity"`
	Adult         bool           `json:"adult"`
	Media         *seerrMedia    `json:"mediaInfo"`
	Title         string         `json:"title,omitempty"`
	OriginalTitle string         `json:"originalTitle,omitempty"`
	ReleaseDate   string         `json:"releaseDate,omitempty"`
	Runtime       *int           `json:"runtime,omitempty"`
	Name          string         `json:"name,omitempty"`
	OriginalName  string         `json:"originalName,omitempty"`
	AirDate       string         `json:"firstAirDate,omitempty"`
	Seasons       *[]seerrSeason `json:"seasons,omitempty"`
	SeasonCount   *int           `json:"numberOfSeasons,omitempty"`
	External      seerrExternal  `json:"externalIds"`
}

type seerrSearch struct {
	Page    int          `json:"page"`
	Pages   int          `json:"totalPages"`
	Total   int          `json:"totalResults"`
	Results []seerrTitle `json:"results"`
}

type seerrPage struct {
	Pages int `json:"pages"`
	Size  int `json:"pageSize"`
	Total int `json:"results"`
	Page  int `json:"page"`
}

type seerrList struct {
	Page    seerrPage          `json:"pageInfo"`
	Results []seerrRequestView `json:"results"`
}

type seerrRequestedSeason struct {
	ID     int `json:"id"`
	Number int `json:"seasonNumber"`
	Status int `json:"status"`
}

type seerrRequestView struct {
	ID       int64                  `json:"id"`
	Status   int                    `json:"status"`
	Type     string                 `json:"type"`
	FourK    bool                   `json:"is4k"`
	Media    seerrMedia             `json:"media"`
	Seasons  []seerrRequestedSeason `json:"seasons"`
	Created  time.Time              `json:"createdAt"`
	Updated  time.Time              `json:"updatedAt"`
	By       seerrUser              `json:"requestedBy"`
	Modified *seerrUser             `json:"modifiedBy"`
}
