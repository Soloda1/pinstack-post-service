package post_repository_postgres

import (
	"context"
	"log/slog"
	"time"

	model "pinstack-post-service/internal/domain/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
)

func (p *PostRepository) ListByAuthors(ctx context.Context, authorIDs []int64, before *model.PostCursor, limit int) (posts []*model.Post, err error) {
	start := time.Now()
	defer func() {
		p.metrics.RecordDatabaseQueryDuration("post_list_by_authors", time.Since(start))
		p.metrics.IncrementDatabaseQueries("post_list_by_authors", err == nil)
	}()
	if len(authorIDs) == 0 {
		return []*model.Post{}, nil
	}

	query := `
		SELECT id, author_id, title, content, created_at, updated_at
		FROM posts
		WHERE author_id = ANY(@author_ids::bigint[])
	`
	args := pgx.NamedArgs{"author_ids": authorIDs, "limit": limit}
	if before != nil {
		query += " AND (created_at, id) < (@before_date, @before_id)"
		args["before_date"] = before.CreatedAt
		args["before_id"] = before.PostID
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT @limit"

	rows, err := p.db.Query(ctx, query, args)
	if err != nil {
		p.log.Error("Failed to query posts by authors", slog.String("error", err.Error()))
		return nil, custom_errors.ErrDatabaseQuery
	}
	defer rows.Close()

	posts = make([]*model.Post, 0)
	for rows.Next() {
		var post model.Post
		var createdAt, updatedAt time.Time
		err := rows.Scan(&post.ID, &post.AuthorID, &post.Title, &post.Content, &createdAt, &updatedAt)
		if err != nil {
			p.log.Error("Failed to scan post by authors", slog.String("error", err.Error()))
			return nil, custom_errors.ErrDatabaseQuery
		}
		post.CreatedAt = pgtype.Timestamp{Time: createdAt.UTC(), Valid: true}
		post.UpdatedAt = pgtype.Timestamp{Time: updatedAt.UTC(), Valid: true}
		posts = append(posts, &post)
	}
	if err := rows.Err(); err != nil {
		p.log.Error("Error during posts by authors iteration", slog.String("error", err.Error()))
		return nil, custom_errors.ErrDatabaseQuery
	}
	return posts, nil
}
