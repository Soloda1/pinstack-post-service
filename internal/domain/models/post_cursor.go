package model

import "time"

type PostCursor struct {
	CreatedAt time.Time
	PostID    int64
}
