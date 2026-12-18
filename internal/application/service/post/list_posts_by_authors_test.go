package post_service

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
	"github.com/stretchr/testify/require"

	model "pinstack-post-service/internal/domain/models"
	"pinstack-post-service/internal/infrastructure/logger"
	"pinstack-post-service/internal/infrastructure/outbound/metrics/prometheus"
	mediamock "pinstack-post-service/mocks/media"
	postmock "pinstack-post-service/mocks/post"
	tagmock "pinstack-post-service/mocks/tag"
	usermock "pinstack-post-service/mocks/user"
)

func TestPostService_ListPostsByAuthors(t *testing.T) {
	t.Run("empty authors skip the repository", func(t *testing.T) {
		svc := NewPostService(nil, nil, nil, nil, logger.New("test"), nil, prometheus.NewPrometheusMetricsProvider())
		posts, next, err := svc.ListPostsByAuthors(context.Background(), nil, nil, 1)
		require.NoError(t, err)
		require.Equal(t, []*model.PostDetailed{}, posts)
		require.Nil(t, next)
	})

	t.Run("lookahead determines the cursor without loading details for the extra row", func(t *testing.T) {
		ctx := context.Background()
		authorIDs := []int64{7, 8}
		created := time.Date(2026, 12, 1, 0, 0, 0, 123456000, time.UTC)
		first := &model.Post{ID: 31, AuthorID: 7, CreatedAt: pgtype.Timestamp{Time: created, Valid: true}}
		second := &model.Post{ID: 21, AuthorID: 7, CreatedAt: pgtype.Timestamp{Time: created, Valid: true}}
		third := &model.Post{ID: 11, AuthorID: 8, CreatedAt: pgtype.Timestamp{Time: created, Valid: true}}
		followCursor := &model.PostCursor{CreatedAt: created, PostID: 21}

		posts := postmock.NewRepository(t)
		media := mediamock.NewRepository(t)
		tags := tagmock.NewRepository(t)
		users := usermock.NewClient(t)
		svc := NewPostService(posts, tags, media, nil, logger.New("test"), users, prometheus.NewPrometheusMetricsProvider())
		posts.On("ListByAuthors", ctx, authorIDs, (*model.PostCursor)(nil), 3).
			Return([]*model.Post{first, second, third}, nil).Once()
		attachment := &model.PostMedia{ID: 1, PostID: 31, Type: "image", Position: 1}
		tag := &model.Tag{ID: 1, Name: "news"}
		media.On("GetByPost", ctx, first.ID).Return([]*model.PostMedia{attachment}, nil).Once()
		tags.On("FindByPost", ctx, first.ID).Return([]*model.Tag{tag}, nil).Once()
		media.On("GetByPost", ctx, second.ID).Return(nil, custom_errors.ErrMediaNotFound).Once()
		tags.On("FindByPost", ctx, second.ID).Return(nil, custom_errors.ErrTagsNotFound).Once()
		author := &model.User{ID: 7, Username: "author"}
		users.On("GetUser", ctx, int64(7)).Return(author, nil).Once()

		page, next, err := svc.ListPostsByAuthors(ctx, authorIDs, nil, 2)

		require.NoError(t, err)
		require.Equal(t, []*model.PostDetailed{
			{Post: first, Author: author, Media: []*model.PostMedia{attachment}, Tags: []*model.Tag{tag}},
			{Post: second, Author: author},
		}, page)
		require.Equal(t, followCursor, next)
		users.AssertNumberOfCalls(t, "GetUser", 1)

		posts.On("ListByAuthors", ctx, authorIDs, followCursor, 3).
			Return([]*model.Post{third}, nil).Once()
		media.On("GetByPost", ctx, third.ID).Return(nil, custom_errors.ErrMediaNotFound).Once()
		tags.On("FindByPost", ctx, third.ID).Return(nil, custom_errors.ErrTagsNotFound).Once()
		users.On("GetUser", ctx, int64(8)).Return(nil, custom_errors.ErrUserNotFound).Once()

		page, last, err := svc.ListPostsByAuthors(ctx, authorIDs, next, 2)

		require.NoError(t, err)
		require.Equal(t, []*model.PostDetailed{{Post: third}}, page)
		require.Nil(t, last)
	})
}
