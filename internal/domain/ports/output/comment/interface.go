package comment_repository

import (
	"context"
	"errors"

	model "pinstack-post-service/internal/domain/models"
)

var ErrCommentNotFound = errors.New("comment not found")

type Repository interface {
	Create(ctx context.Context, postID, authorID int64, content string) (*model.Comment, error)
	ListByPost(ctx context.Context, postID int64, before *model.CommentCursor, limit int) ([]*model.Comment, error)
	Update(ctx context.Context, postID, commentID, authorID int64, content string) (*model.Comment, error)
	Delete(ctx context.Context, postID, commentID, authorID int64) error
}
