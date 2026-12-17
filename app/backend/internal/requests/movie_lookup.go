package requests

import "github.com/HolyArrs/holyarrs/app/backend/internal/metadata"

// MovieLookup is a looked-up movie with what the Library knows of it.
type MovieLookup struct {
	metadata.Movie
	// Card is the picked wide card art and logo, as Explore's cards have.
	Card     *metadata.CardArt `json:"card,omitempty"`
	TitleID  int64             `json:"title_id,omitempty"` // set when already in the Library
	NeverAdd bool              `json:"never_add"`
	// OwnedOn names the media servers holding it in a library counted as owned.
	OwnedOn []string `json:"owned_on,omitempty"`
	// Ask is the open request for it, if someone asked.
	Ask *AskBrief `json:"ask,omitempty"`
	// Ask4K is the open request for a 4K copy, if someone asked.
	Ask4K *AskBrief `json:"ask_4k,omitempty"`
	// Has4K: the Library copy has a 4K Version, so no 4K ask is needed.
	Has4K bool `json:"has_4k,omitempty"`
	// Copies are the request lines the Library copy already answers: "4k",
	// the ids of lines kept as their own copy, and "main" for the plain copy.
	Copies []string `json:"copies,omitempty"`
	// LineAsks are the open asks on lines kept as their own copy other than
	// 4K (a dub kept beside the original), by line id.
	LineAsks map[string]*AskBrief `json:"line_asks,omitempty"`
	// Hidden: hidden from browsing; managers still find it here to add it.
	Hidden bool `json:"hidden,omitempty"`
}

type MovieResults struct {
	Movies      []MovieLookup `json:"movies"`
	Attribution string        `json:"attribution"`
}
