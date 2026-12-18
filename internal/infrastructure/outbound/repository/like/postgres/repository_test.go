package like_repository_postgres_test

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	model "pinstack-post-service/internal/domain/models"
	postgres "pinstack-post-service/internal/infrastructure/outbound/repository/like/postgres"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
	"github.com/stretchr/testify/require"
)

const likesMigration = "000003_create_post_likes"

func TestPostLikesPostgres(t *testing.T) {
	ctx, conn, pool := openLikeSchema(t)
	postID := addPost(t, ctx, conn)
	secondPostID := addPost(t, ctx, conn)
	_, err := conn.Exec(ctx, "INSERT INTO post_comments (post_id, author_id, content) VALUES ($1, 21, 'Existing comment')", secondPostID)
	require.NoError(t, err)
	applyMigration(t, ctx, conn, likesMigration+".up.sql")

	repo := postgres.NewLikeRepository(pool)
	requested := []int64{secondPostID, postID, postID, 99999}
	summaries, err := repo.Summaries(ctx, requested, 21)
	require.NoError(t, err)
	require.Equal(t, map[int64]model.PostLikeSummary{postID: {}, secondPostID: {}}, summaries)
	summaries, err = repo.Summaries(ctx, nil, 21)
	require.NoError(t, err)
	require.Empty(t, summaries)

	require.NoError(t, repo.Remove(ctx, postID, 21))
	require.NoError(t, repo.Set(ctx, postID, 21))
	require.NoError(t, repo.Set(ctx, postID, 21))
	require.NoError(t, repo.Set(ctx, postID, 22))
	require.NoError(t, repo.Set(ctx, secondPostID, 22))

	for _, viewer := range []struct {
		id            int64
		first, second bool
	}{
		{id: 21, first: true},
		{id: 22, first: true, second: true},
		{id: 23},
		{id: 0},
	} {
		summaries, err := repo.Summaries(ctx, requested, viewer.id)
		require.NoError(t, err)
		require.Equal(t, map[int64]model.PostLikeSummary{
			postID:       {Count: 2, LikedByViewer: viewer.first},
			secondPostID: {Count: 1, LikedByViewer: viewer.second},
		}, summaries)
	}

	require.NoError(t, repo.Remove(ctx, postID, 21))
	require.NoError(t, repo.Remove(ctx, postID, 21))
	summaries, err = repo.Summaries(ctx, []int64{postID}, 22)
	require.NoError(t, err)
	require.Equal(t, model.PostLikeSummary{Count: 1, LikedByViewer: true}, summaries[postID])

	_, err = conn.Exec(ctx, "DELETE FROM posts WHERE id = $1", postID)
	require.NoError(t, err)
	require.ErrorIs(t, repo.Set(ctx, postID, 21), custom_errors.ErrPostNotFound)
	require.ErrorIs(t, repo.Remove(ctx, postID, 21), custom_errors.ErrPostNotFound)
	require.Zero(t, likeRows(t, ctx, conn, postID))
	require.Equal(t, 1, likeRows(t, ctx, conn, secondPostID))
	summaries, err = repo.Summaries(ctx, []int64{postID, secondPostID}, 22)
	require.NoError(t, err)
	require.Equal(t, map[int64]model.PostLikeSummary{
		secondPostID: {Count: 1, LikedByViewer: true},
	}, summaries)

	applyMigration(t, ctx, conn, likesMigration+".down.sql")
	var dropped bool
	require.NoError(t, conn.QueryRow(ctx, "SELECT to_regclass('post_likes') IS NULL").Scan(&dropped))
	require.True(t, dropped)
	var preserved int
	require.NoError(t, conn.QueryRow(ctx, "SELECT count(*) FROM post_comments WHERE post_id = $1", secondPostID).Scan(&preserved))
	require.Equal(t, 1, preserved)
	require.NoError(t, conn.QueryRow(ctx, "SELECT count(*) FROM posts WHERE id = $1", secondPostID).Scan(&preserved))
	require.Equal(t, 1, preserved)
}

func TestDuplicateLikesAndConcurrentPostDeletion(t *testing.T) {
	ctx, conn, pool := openLikeSchema(t)
	applyMigration(t, ctx, conn, likesMigration+".up.sql")
	postID := addPost(t, ctx, conn)
	repo := postgres.NewLikeRepository(pool)

	const requests = 12
	start := make(chan struct{})
	results := make(chan error, requests)
	for range requests {
		go func() {
			<-start
			results <- repo.Set(ctx, postID, 21)
		}()
	}
	close(start)
	for range requests {
		require.NoError(t, <-results)
	}
	require.Equal(t, 1, likeRows(t, ctx, conn, postID))

	writer, err := pool.Acquire(ctx)
	require.NoError(t, err)
	defer writer.Release()
	writerPID := int32(writer.Conn().PgConn().PID())

	deleting, err := conn.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = deleting.Rollback(ctx) }()
	_, err = deleting.Exec(ctx, "DELETE FROM posts WHERE id = $1", postID)
	require.NoError(t, err)

	finished := make(chan struct{})
	writeCtx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		<-finished
	}()
	var writeErr error
	go func() {
		defer close(finished)
		writeErr = postgres.NewLikeRepository(writer).Set(writeCtx, postID, 22)
	}()

	require.Eventually(t, func() bool {
		var blocked bool
		err := deleting.QueryRow(ctx, "SELECT pg_backend_pid() = ANY(pg_blocking_pids($1))", writerPID).Scan(&blocked)
		return err == nil && blocked
	}, 3*time.Second, 20*time.Millisecond)
	require.NoError(t, deleting.Commit(ctx))
	<-finished
	require.ErrorIs(t, writeErr, custom_errors.ErrPostNotFound)
	require.Zero(t, likeRows(t, ctx, conn, postID))
}

func openLikeSchema(t *testing.T) (context.Context, *pgx.Conn, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("POST_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("POST_TEST_DATABASE_URL is required for the PostgreSQL test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	conn, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(context.Background()) })

	schema := pgx.Identifier{"likes_test_" + rand.Text()}.Sanitize()
	_, err = conn.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := conn.Exec(cleanupCtx, "DROP SCHEMA "+schema+" CASCADE")
		require.NoError(t, err)
	})
	_, err = conn.Exec(ctx, "SET search_path TO "+schema)
	require.NoError(t, err)
	applyMigration(t, ctx, conn, "000001_init_post_service_tables.up.sql")
	applyMigration(t, ctx, conn, "000002_create_post_comments.up.sql")

	config, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	config.ConnConfig.RuntimeParams["search_path"] = schema
	config.MaxConns = 8
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return ctx, conn, pool
}

func applyMigration(t *testing.T, ctx context.Context, conn *pgx.Conn, filename string) {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "..", "migrations", filename))
	require.NoError(t, err)
	_, err = conn.Exec(ctx, string(contents))
	require.NoError(t, err)
}

func addPost(t *testing.T, ctx context.Context, conn *pgx.Conn) int64 {
	t.Helper()
	var postID int64
	require.NoError(t, conn.QueryRow(ctx, "INSERT INTO posts (author_id, title) VALUES (10, 'Post') RETURNING id").Scan(&postID))
	return postID
}

func likeRows(t *testing.T, ctx context.Context, conn *pgx.Conn, postID int64) int {
	t.Helper()
	var count int
	require.NoError(t, conn.QueryRow(ctx, "SELECT count(*) FROM post_likes WHERE post_id = $1", postID).Scan(&count))
	return count
}
