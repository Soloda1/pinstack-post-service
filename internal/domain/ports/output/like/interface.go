package like_repository

import (
	"context"

	model "pinstack-post-service/internal/domain/models"
)

type Repository interface {
	Set(ctx context.Context, postID, userID int64) error
	Remove(ctx context.Context, postID, userID int64) error
	// Summaries includes zero counts for existing posts and omits missing posts.
	// Use viewerID zero for public totals.
	Summaries(ctx context.Context, postIDs []int64, viewerID int64) (map[int64]model.PostLikeSummary, error)
}
