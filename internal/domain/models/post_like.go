package model

// PostLikeSummary contains the public total and the given viewer's state.
type PostLikeSummary struct {
	Count         int64
	LikedByViewer bool
}
