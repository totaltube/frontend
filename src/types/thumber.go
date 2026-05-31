package types

type Thumber interface {
	ThumbTemplate(thumbFormatName ...string) string
	Thumb(thumbFormatName ...string) string
	HiresThumb(thumbFormatName ...string) string
	SelectedThumb(thumbFormatName ...string) int
}
