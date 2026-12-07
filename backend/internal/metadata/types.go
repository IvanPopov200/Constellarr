package metadata

type Title struct {
	IMDbID        string   `json:"imdbId"`
	Title         string   `json:"title"`
	Year          int      `json:"year"`
	Type          string   `json:"type"`
	TotalSeasons  int      `json:"totalSeasons,omitempty"`
	Released      string   `json:"released"`
	Rating        *float64 `json:"rating"`
	Votes         int      `json:"votes"`
	Runtime       int      `json:"runtime"`
	Directors     []string `json:"directors"`
	Cast          []string `json:"cast"`
	Genres        []string `json:"genres"`
	Languages     []string `json:"languages"`
	Countries     []string `json:"countries"`
	Certification string   `json:"certification"`
	Poster        string   `json:"poster"`
	Plot          string   `json:"plot"`
	// Ratings lists OMDb's critic scores, such as Rotten Tomatoes and Metacritic, as the source prints them.
	Ratings []Rating `json:"ratings,omitempty"`
}

type Rating struct {
	Source string `json:"source"`
	Value  string `json:"value"`
}

type Episode struct {
	IMDbID  string `json:"imdbId"`
	Title   string `json:"title"`
	Season  int    `json:"season"`
	Number  int    `json:"number"`
	AirDate string `json:"airDate"`
	// AirsAt is the UTC RFC 3339 broadcast instant, empty when the source gives no time.
	AirsAt string   `json:"airsAt,omitempty"`
	Rating *float64 `json:"rating"`
	// TVmazeID identifies TVmaze episodes; its unnumbered specials arrive as season 0, number 0.
	TVmazeID int `json:"tvmazeId,omitempty"`
}
