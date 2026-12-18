package post_repository

import (
	"context"
	"pinstack-post-service/internal/domain/models"
)

//go:generate mockery --name Repository --dir . --output ../../../mocks/post --outpkg mocks --with-expecter --filename PostRepository.go
type Repository interface {
	Create(ctx context.Context, post *model.Post) (*model.Post, error)
	GetByID(ctx context.Context, id int64) (*model.Post, error)
	GetByAuthor(ctx context.Context, authorID int64) ([]*model.Post, error)
	Update(ctx context.Context, id int64, update *model.UpdatePostDTO) (*model.Post, error)
	Delete(ctx context.Context, id int64) error
	List(ctx context.Context, filters model.PostFilters) ([]*model.Post, int, error)
	ListByAuthors(ctx context.Context, authorIDs []int64, before *model.PostCursor, limit int) ([]*model.Post, error)
}
