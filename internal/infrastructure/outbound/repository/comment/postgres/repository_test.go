package comment_repository_postgres_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	model "pinstack-post-service/internal/domain/models"
	comment_repository "pinstack-post-service/internal/domain/ports/output/comment"
	postgres "pinstack-post-service/internal/infrastructure/outbound/repository/comment/postgres"

	"github.com/jackc/pgx/v5"
	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
	"github.com/stretchr/testify/require"
)

func TestCommentRepositoryPostgres(t *testing.T) {
	ctx, conn, _ := openCommentTestSchema(t)
	applyMigration(t, ctx, conn, "000001_init_post_service_tables.up.sql")
	postID := addPost(t, ctx, conn)
	secondPostID := addPost(t, ctx, conn)
	applyMigration(t, ctx, conn, "000002_create_post_comments.up.sql")

	repo := postgres.NewCommentRepository(conn)
	empty, err := repo.ListByPost(ctx, postID, nil, 2)
	require.NoError(t, err)
	require.Equal(t, []*model.Comment{}, empty)
	_, err = repo.ListByPost(ctx, 999, nil, 2)
	require.ErrorIs(t, err, custom_errors.ErrPostNotFound)

	first, err := repo.Create(ctx, postID, 11, "Первый текст")
	require.NoError(t, err)
	require.Equal(t, postID, first.PostID)
	require.Equal(t, int64(11), first.AuthorID)
	require.Equal(t, "Первый текст", first.Content)
	require.Equal(t, first.CreatedAt, first.UpdatedAt)
	second, err := repo.Create(ctx, postID, 12, "Второй текст")
	require.NoError(t, err)
	other, err := repo.Create(ctx, secondPostID, 11, "Другой пост")
	require.NoError(t, err)

	// The same instant for both comments forces the secondary ID sort.
	_, err = conn.Exec(ctx, "SET TIME ZONE 'Asia/Tokyo'")
	require.NoError(t, err)
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 654321000, time.UTC)
	_, err = conn.Exec(ctx, "UPDATE post_comments SET created_at = $1 WHERE post_id = $2", stamp, postID)
	require.NoError(t, err)

	page, err := repo.ListByPost(ctx, postID, nil, 1)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, second.ID, page[0].ID)
	require.Equal(t, stamp, page[0].CreatedAt)
	before := &model.CommentCursor{CreatedAt: page[0].CreatedAt, CommentID: page[0].ID}

	_, err = repo.Update(ctx, secondPostID, first.ID, first.AuthorID, "Неверный пост")
	require.ErrorIs(t, err, comment_repository.ErrCommentNotFound)
	require.ErrorIs(t, repo.Delete(ctx, secondPostID, first.ID, first.AuthorID), comment_repository.ErrCommentNotFound)
	_, err = repo.Update(ctx, postID, first.ID, second.AuthorID, "Неверный автор")
	require.ErrorIs(t, err, custom_errors.ErrForbidden)
	require.ErrorIs(t, repo.Delete(ctx, postID, first.ID, second.AuthorID), custom_errors.ErrForbidden)

	edited, err := repo.Update(ctx, postID, first.ID, first.AuthorID, "Исправленный текст")
	require.NoError(t, err)
	require.Equal(t, first.ID, edited.ID)
	require.Equal(t, first.AuthorID, edited.AuthorID)
	require.Equal(t, "Исправленный текст", edited.Content)
	require.Equal(t, stamp, edited.CreatedAt)
	require.False(t, edited.UpdatedAt.Before(first.UpdatedAt))

	newest, err := repo.Create(ctx, postID, 11, "Появился между страницами")
	require.NoError(t, err)
	require.NoError(t, repo.Delete(ctx, postID, second.ID, second.AuthorID))
	require.ErrorIs(t, repo.Delete(ctx, postID, second.ID, second.AuthorID), comment_repository.ErrCommentNotFound)
	remaining, err := repo.ListByPost(ctx, postID, before, 2)
	require.NoError(t, err)
	require.Equal(t, []*model.Comment{edited}, remaining)

	page, err = repo.ListByPost(ctx, postID, nil, 3)
	require.NoError(t, err)
	require.Equal(t, []*model.Comment{newest, edited}, page)

	_, err = conn.Exec(ctx, "DELETE FROM posts WHERE id = $1", postID)
	require.NoError(t, err)
	_, err = repo.Create(ctx, postID, 11, "Пост удалён")
	require.ErrorIs(t, err, custom_errors.ErrPostNotFound)
	_, err = repo.ListByPost(ctx, postID, nil, 1)
	require.ErrorIs(t, err, custom_errors.ErrPostNotFound)
	var count int
	require.NoError(t, conn.QueryRow(ctx, "SELECT count(*) FROM post_comments WHERE post_id = $1", postID).Scan(&count))
	require.Zero(t, count)
	page, err = repo.ListByPost(ctx, secondPostID, nil, 1)
	require.NoError(t, err)
	require.Equal(t, []*model.Comment{other}, page)

	applyMigration(t, ctx, conn, "000002_create_post_comments.down.sql")
	var commentsDropped bool
	require.NoError(t, conn.QueryRow(ctx, "SELECT to_regclass('post_comments') IS NULL").Scan(&commentsDropped))
	require.True(t, commentsDropped)
	require.NoError(t, conn.QueryRow(ctx, "SELECT count(*) FROM posts WHERE id = $1", secondPostID).Scan(&count))
	require.Equal(t, 1, count)
}

func TestCommentCreateWhileDeletingPost(t *testing.T) {
	ctx, conn, dsn := openCommentTestSchema(t)
	applyMigration(t, ctx, conn, "000001_init_post_service_tables.up.sql")
	applyMigration(t, ctx, conn, "000002_create_post_comments.up.sql")
	postID := addPost(t, ctx, conn)

	writer, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = writer.Close(context.Background()) })
	var searchPath string
	require.NoError(t, conn.QueryRow(ctx, "SHOW search_path").Scan(&searchPath))
	_, err = writer.Exec(ctx, "SELECT set_config('search_path', $1, false)", searchPath)
	require.NoError(t, err)

	deleting, err := conn.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = deleting.Rollback(ctx) }()
	_, err = deleting.Exec(ctx, "DELETE FROM posts WHERE id = $1", postID)
	require.NoError(t, err)

	writerPID := int32(writer.PgConn().PID())
	finished := make(chan struct{})
	writeCtx, cancelWrite := context.WithCancel(ctx)
	defer func() {
		cancelWrite()
		<-finished
	}()
	var createErr error
	go func() {
		defer close(finished)
		_, createErr = postgres.NewCommentRepository(writer).Create(writeCtx, postID, 11, "Одновременная запись")
	}()

	require.Eventually(t, func() bool {
		var blocked bool
		err := deleting.QueryRow(ctx, "SELECT pg_backend_pid() = ANY(pg_blocking_pids($1))", writerPID).Scan(&blocked)
		return err == nil && blocked
	}, 3*time.Second, 20*time.Millisecond)
	require.NoError(t, deleting.Commit(ctx))

	<-finished
	require.ErrorIs(t, createErr, custom_errors.ErrPostNotFound)
	var count int
	require.NoError(t, conn.QueryRow(ctx, "SELECT count(*) FROM post_comments WHERE post_id = $1", postID).Scan(&count))
	require.Zero(t, count)
}

func openCommentTestSchema(t *testing.T) (context.Context, *pgx.Conn, string) {
	t.Helper()
	dsn := os.Getenv("POST_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("POST_TEST_DATABASE_URL is required for the PostgreSQL test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	conn, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(context.Background()) })

	var suffix [8]byte
	_, err = rand.Read(suffix[:])
	require.NoError(t, err)
	schema := pgx.Identifier{"comments_test_" + hex.EncodeToString(suffix[:])}.Sanitize()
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
	return ctx, conn, dsn
}

func applyMigration(t *testing.T, ctx context.Context, conn *pgx.Conn, filename string) {
	t.Helper()
	sql, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "..", "migrations", filename))
	require.NoError(t, err)
	_, err = conn.Exec(ctx, string(sql))
	require.NoError(t, err)
}

func addPost(t *testing.T, ctx context.Context, conn *pgx.Conn) int64 {
	t.Helper()
	var postID int64
	require.NoError(t, conn.QueryRow(ctx, "INSERT INTO posts (author_id, title) VALUES (10, 'Test') RETURNING id").Scan(&postID))
	return postID
}
