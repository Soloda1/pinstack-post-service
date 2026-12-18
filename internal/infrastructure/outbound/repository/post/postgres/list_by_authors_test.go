package post_repository_postgres_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	model "pinstack-post-service/internal/domain/models"
	"pinstack-post-service/internal/infrastructure/logger"
	"pinstack-post-service/internal/infrastructure/outbound/metrics/prometheus"
	postrepo "pinstack-post-service/internal/infrastructure/outbound/repository/post/postgres"
)

func TestPostRepository_ListByAuthorsPostgres(t *testing.T) {
	dsn := os.Getenv("POST_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("POST_TEST_DATABASE_URL is required for the PostgreSQL test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close(context.Background()) })
	_, err = db.Exec(ctx, `
		SET TIME ZONE 'Asia/Tokyo';
		CREATE TEMP TABLE posts (
			id bigint PRIMARY KEY, author_id bigint NOT NULL, title text NOT NULL, content text,
			created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
		);
		INSERT INTO posts (id, author_id, title, created_at, updated_at)
		VALUES (1, 7, 'older', '2026-12-01 10:00:00Z', '2026-12-12 10:00:00Z'),
		       (2, 8, 'same date', '2026-12-02 10:00:00.123456Z', '2026-12-02 10:00:00Z'),
		       (3, 7, 'same date with higher ID', '2026-12-02 10:00:00.123456Z', '2026-12-02 10:00:00Z'),
		       (4, 9, 'unrelated author', '2026-12-04 10:00:00Z', '2026-12-04 10:00:00Z')
	`)
	require.NoError(t, err)
	repo := postrepo.NewPostRepository(db, logger.New("test"), prometheus.NewPrometheusMetricsProvider())
	authors := []int64{7, 8, 7}
	first, err := repo.ListByAuthors(ctx, authors, nil, 1)
	require.NoError(t, err)
	require.Len(t, first, 1)
	require.Equal(t, int64(3), first[0].ID)
	expectedDate := time.Date(2026, 12, 2, 10, 0, 0, 123456000, time.UTC)
	require.Equal(t, expectedDate, first[0].CreatedAt.Time)

	_, err = db.Exec(ctx, `
		INSERT INTO posts (id, author_id, title, created_at, updated_at)
		VALUES (5, 8, 'published between requests', '2026-12-05 10:00:00Z', '2026-12-05 10:00:00Z')
	`)
	require.NoError(t, err)
	cursor := &model.PostCursor{CreatedAt: first[0].CreatedAt.Time, PostID: first[0].ID}
	second, err := repo.ListByAuthors(ctx, authors, cursor, 3)
	require.NoError(t, err)
	require.Len(t, second, 2)
	require.Equal(t, int64(2), second[0].ID)
	require.Equal(t, int64(1), second[1].ID)

	empty, err := repo.ListByAuthors(ctx, nil, nil, 5)
	require.NoError(t, err)
	require.Empty(t, empty)
}
