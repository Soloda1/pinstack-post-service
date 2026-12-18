package model

import "time"

// PostCursor identifies an exclusive position in descending creation time and ID order.
type PostCursor struct {
	CreatedAt time.Time
	PostID    int64
}
