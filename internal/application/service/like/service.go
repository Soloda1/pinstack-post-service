package like_service

import (
	"context"

	model "pinstack-post-service/internal/domain/models"
	like_repository "pinstack-post-service/internal/domain/ports/output/like"

	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
)

type Service struct {
	repo like_repository.Repository
}

func NewService(repo like_repository.Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) Set(ctx context.Context, postID, userID int64) error {
	if postID <= 0 || userID <= 0 {
		return custom_errors.ErrInvalidInput
	}
	return s.repo.Set(ctx, postID, userID)
}

func (s *Service) Remove(ctx context.Context, postID, userID int64) error {
	if postID <= 0 || userID <= 0 {
		return custom_errors.ErrInvalidInput
	}
	return s.repo.Remove(ctx, postID, userID)
}

// Get returns the count for a post. Viewer ID zero requests only the public count.
func (s *Service) Get(ctx context.Context, postID, viewerID int64) (model.PostLikeSummary, error) {
	if postID <= 0 {
		return model.PostLikeSummary{}, custom_errors.ErrInvalidInput
	}
	summaries, err := s.Summaries(ctx, []int64{postID}, viewerID)
	if err != nil {
		return model.PostLikeSummary{}, err
	}
	summary, found := summaries[postID]
	if !found {
		return model.PostLikeSummary{}, custom_errors.ErrPostNotFound
	}
	return summary, nil
}

func (s *Service) Summaries(ctx context.Context, postIDs []int64, viewerID int64) (map[int64]model.PostLikeSummary, error) {
	if viewerID < 0 {
		return nil, custom_errors.ErrInvalidInput
	}
	return s.repo.Summaries(ctx, postIDs, viewerID)
}
