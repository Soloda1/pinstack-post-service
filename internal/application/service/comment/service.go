package comment_service

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	model "pinstack-post-service/internal/domain/models"
	comment_repository "pinstack-post-service/internal/domain/ports/output/comment"

	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
)

const (
	maxContentLength = 2000
	maxPageSize      = 100
)

type Service struct {
	repo comment_repository.Repository
}

func NewService(repo comment_repository.Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) CreateComment(ctx context.Context, postID, authorID int64, content string) (*model.Comment, error) {
	if postID <= 0 || authorID <= 0 {
		return nil, custom_errors.ErrInvalidInput
	}
	text, err := normalizeContent(content)
	if err != nil {
		return nil, err
	}
	return s.repo.Create(ctx, postID, authorID, text)
}

func (s *Service) ListComments(ctx context.Context, postID int64, before *model.CommentCursor, limit int) ([]*model.Comment, *model.CommentCursor, error) {
	if postID <= 0 || limit < 1 || limit > maxPageSize {
		return nil, nil, custom_errors.ErrInvalidInput
	}
	if before != nil && (before.PostID != postID || before.CommentID <= 0 || before.CreatedAt.IsZero()) {
		return nil, nil, fmt.Errorf("%w: invalid comment cursor", custom_errors.ErrInvalidInput)
	}

	page, err := s.repo.ListByPost(ctx, postID, before, limit+1)
	if err != nil {
		return nil, nil, err
	}
	if len(page) <= limit {
		return page, nil, nil
	}
	page = page[:limit]
	last := page[len(page)-1]
	return page, &model.CommentCursor{
		PostID:    postID,
		CommentID: last.ID,
		CreatedAt: last.CreatedAt,
	}, nil
}

func (s *Service) UpdateComment(ctx context.Context, postID, commentID, authorID int64, content string) (*model.Comment, error) {
	if postID <= 0 || commentID <= 0 || authorID <= 0 {
		return nil, custom_errors.ErrInvalidInput
	}
	text, err := normalizeContent(content)
	if err != nil {
		return nil, err
	}
	return s.repo.Update(ctx, postID, commentID, authorID, text)
}

func (s *Service) DeleteComment(ctx context.Context, postID, commentID, authorID int64) error {
	if postID <= 0 || commentID <= 0 || authorID <= 0 {
		return custom_errors.ErrInvalidInput
	}
	return s.repo.Delete(ctx, postID, commentID, authorID)
}

func normalizeContent(content string) (string, error) {
	text := strings.TrimSpace(content)
	if text == "" || strings.IndexByte(text, 0) >= 0 || !utf8.ValidString(text) || utf8.RuneCountInString(text) > maxContentLength {
		return "", fmt.Errorf("%w: comment content must contain 1 to 2000 Unicode code points and no null character", custom_errors.ErrInvalidInput)
	}
	return text, nil
}
