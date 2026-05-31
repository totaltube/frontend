package types

// Comment - matching Minion's internal mtypes.Comment
type Comment struct {
	ID             int64  `json:"id"`
	Rid            int64  `json:"rid"`
	Nick           string `json:"nick"`
	ContentMarked  string `json:"content_marked"`
	Date           string `json:"date"`
	EmailEncrypted string `json:"email_encrypted"`
	Link           string `json:"link"`
	UA             string `json:"ua"`
	IsCollapsed    bool   `json:"is_collapsed"`
	IsPending      bool   `json:"is_pending"`
	IsPinned       bool   `json:"is_pinned"`
	IsAllowReply   bool   `json:"is_allow_reply"`
	IsVerified     bool   `json:"is_verified"`
	BadgeName      string `json:"badge_name"`
	BadgeColor     string `json:"badge_color"`
	IPRegion       string `json:"ip_region,omitempty"`
	Visible        bool   `json:"visible"`
	VoteUp         int    `json:"vote_up"`
	VoteDown       int    `json:"vote_down"`
	PageKey        string `json:"page_key"`
	PageURL        string `json:"page_url"`
	SiteName       string `json:"site_name"`
	Path           string `json:"path"`
	Avatar         string `json:"avatar"`
	ReplyCount     int    `json:"reply_count"`
	LastReplyAt    string `json:"last_reply_at,omitempty"`
}
type CommentPage struct {
	ID        uint   `json:"id"`
	AdminOnly bool   `json:"admin_only"`
	Key       string `json:"key"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	SiteName  string `json:"site_name"`
	VoteUp    int    `json:"vote_up"`
	VoteDown  int    `json:"vote_down"`
	PV        int    `json:"pv"`
	Date      string `json:"date"`
}

type CommentsResult struct {
	Comments   []Comment    `json:"comments"`
	Count      int64        `json:"count"`
	RootsCount int64        `json:"roots_count"`
	Page       *CommentPage `json:"page,omitempty"`
}
