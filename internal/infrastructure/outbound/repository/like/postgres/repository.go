package like_repository_postgres

import (
	"context"
	"errors"
	"fmt"

	model "pinstack-post-service/internal/domain/models"
	like_repository "pinstack-post-service/internal/domain/ports/output/like"
	"pinstack-post-service/internal/infrastructure/outbound/repository/postgres/db"

	"github.com/jackc/pgx/v5"
	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
)

type LikeRepository struct {
	db db.PgDB
}

var _ like_repository.Repository = (*LikeRepository)(nil)

func NewLikeRepository(database db.PgDB) *LikeRepository {
	return &LikeRepository{db: database}
}

func (r *LikeRepository) Set(ctx context.Context, postID, userID int64) error {
	const query = `
        INSERT INTO post_likes (post_id, user_id)
        VALUES (@post_id, @user_id)
        ON CONFLICT (post_id, user_id) DO NOTHING
    `
	if err := r.writeLike(ctx, postID, userID, query); err != nil {
		return fmt.Errorf("set post like: %w", err)
	}
	return nil
}

func (r *LikeRepository) Remove(ctx context.Context, postID, userID int64) error {
	const query = `
        DELETE FROM post_likes
        WHERE post_id = @post_id AND user_id = @user_id
    `
	if err := r.writeLike(ctx, postID, userID, query); err != nil {
		return fmt.Errorf("remove post like: %w", err)
	}
	return nil
}

func (r *LikeRepository) writeLike(ctx context.Context, postID, userID int64, query string) error {
	const lockPost = "SELECT 1 FROM posts WHERE id = @post_id FOR KEY SHARE"
	postArgs := pgx.NamedArgs{"post_id": postID}
	args := pgx.NamedArgs{
		"post_id": postID,
		"user_id": userID,
	}
	return pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var exists int
		err := tx.QueryRow(ctx, lockPost, postArgs).Scan(&exists)
		if errors.Is(err, pgx.ErrNoRows) {
			return custom_errors.ErrPostNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, query, args)
		return err
	})
}

func (r *LikeRepository) Summaries(ctx context.Context, postIDs []int64, viewerID int64) (map[int64]model.PostLikeSummary, error) {
	summaries := make(map[int64]model.PostLikeSummary, len(postIDs))
	if len(postIDs) == 0 {
		return summaries, nil
	}
	const query = `
        SELECT p.id, count(l.user_id), coalesce(bool_or(l.user_id = @viewer_id), false)
        FROM posts AS p
        LEFT JOIN post_likes AS l ON l.post_id = p.id
        WHERE p.id = ANY(@post_ids::bigint[])
        GROUP BY p.id
    `
	args := pgx.NamedArgs{
		"post_ids":  postIDs,
		"viewer_id": viewerID,
	}
	rows, err := r.db.Query(ctx, query, args)
	if err != nil {
		return nil, fmt.Errorf("query post like summaries: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var postID int64
		var item model.PostLikeSummary
		if err := rows.Scan(&postID, &item.Count, &item.LikedByViewer); err != nil {
			return nil, fmt.Errorf("scan post like summary: %w", err)
		}
		summaries[postID] = item
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read post like summaries: %w", err)
	}
	return summaries, nil
}
