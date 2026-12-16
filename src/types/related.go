package types

type RelatedItem struct {
	Message   string `json:"message"`
	Type      string `json:"type,omitempty"`
	Id        int64  `json:"id,omitempty"`
	Slug      string `json:"slug,omitempty"`
	Total     int64  `json:"total"`
	SiteTotal *int64 `json:"site_total,omitempty"`
}
