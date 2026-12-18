package post_service

import (
	"context"
	"pinstack-post-service/internal/domain/models"
)

//go:generate mockery --name Service --dir . --output ../../../mocks/post --outpkg mocks --with-expecter --filename PostService.go
type Service interface {
	CreatePost(ctx context.Context, post *model.CreatePostDTO) (*model.PostDetailed, error)
	GetPostByID(ctx context.Context, id int64) (*model.PostDetailed, error)
	ListPosts(ctx context.Context, filters *model.PostFilters) ([]*model.PostDetailed, int, error)
	ListPostsByAuthors(ctx context.Context, authorIDs []int64, before *model.PostCursor, limit int) ([]*model.PostDetailed, *model.PostCursor, error)
	UpdatePost(ctx context.Context, userID int64, id int64, post *model.UpdatePostDTO) error
	DeletePost(ctx context.Context, userID int64, id int64) error
}
