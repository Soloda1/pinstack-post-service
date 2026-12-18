package model

import "time"

type Comment struct {
	ID        int64
	PostID    int64
	AuthorID  int64
	Content   string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type CommentCursor struct {
	CreatedAt time.Time
	CommentID int64
}
