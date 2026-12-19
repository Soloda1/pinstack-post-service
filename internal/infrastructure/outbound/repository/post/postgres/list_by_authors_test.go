package post_repository_postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	model "pinstack-post-service/internal/domain/models"
	"pinstack-post-service/internal/infrastructure/logger"
	"pinstack-post-service/internal/infrastructure/outbound/metrics/prometheus"
	postrepo "pinstack-post-service/internal/infrastructure/outbound/repository/post/postgres"
	"pinstack-post-service/internal/infrastructure/outbound/repository/postgres/db"

	"github.com/jackc/pgx/v5"
	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
	"github.com/stretchr/testify/require"
)

type postDBStub struct {
	db.PgDB
	query func(string, ...any) (pgx.Rows, error)
}

func (s postDBStub) Query(_ context.Context, query string, args ...any) (pgx.Rows, error) {
	return s.query(query, args...)
}

func TestPostRepository_ListByAuthors(t *testing.T) {
	before := &model.PostCursor{CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC), PostID: 7}
	authors := []int64{12, 18}
	database := postDBStub{query: func(query string, args ...any) (pgx.Rows, error) {
		require.Contains(t, query, "author_id = ANY(@author_ids::bigint[])")
		require.Contains(t, query, "(created_at, id) < (@before_date, @before_id)")
		require.Contains(t, query, "ORDER BY created_at DESC, id DESC LIMIT @limit")
		require.Equal(t, []any{pgx.NamedArgs{
			"author_ids": authors, "limit": 3, "before_date": before.CreatedAt, "before_id": before.PostID,
		}}, args)
		return nil, errors.New("query failed")
	}}
	repository := postrepo.NewPostRepository(database, logger.New("test"), prometheus.NewPrometheusMetricsProvider())

	_, err := repository.ListByAuthors(t.Context(), authors, before, 3)
	require.ErrorIs(t, err, custom_errors.ErrDatabaseQuery)
}
