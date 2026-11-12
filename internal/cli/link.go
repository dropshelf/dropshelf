package cli

// Link is a folder's link to a drop, .dropshelf/link.json (section 7.1). Base is the version the
// folder last pushed or pulled, "" before the first.
type Link struct {
	Instance string `json:"instance"`
	Slug     string `json:"slug"`
	Base     string `json:"base,omitempty"`
}
