package comment_repository_postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	model "pinstack-post-service/internal/domain/models"
	comment_repository "pinstack-post-service/internal/domain/ports/output/comment"
	"pinstack-post-service/internal/infrastructure/outbound/repository/postgres/db"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
)

type CommentRepository struct {
	db db.PgDB
}

var _ comment_repository.Repository = (*CommentRepository)(nil)

func NewCommentRepository(database db.PgDB) *CommentRepository {
	return &CommentRepository{db: database}
}

func (r *CommentRepository) Create(ctx context.Context, postID, authorID int64, content string) (*model.Comment, error) {
	const query = `
        INSERT INTO post_comments (post_id, author_id, content)
        VALUES (@post_id, @author_id, @content)
        RETURNING id, post_id, author_id, content, created_at, updated_at
    `
	args := pgx.NamedArgs{
		"post_id":   postID,
		"author_id": authorID,
		"content":   content,
	}
	comment, err := scanComment(r.db.QueryRow(ctx, query, args))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" && pgErr.ConstraintName == "post_comments_post_id_fkey" {
			return nil, custom_errors.ErrPostNotFound
		}
		return nil, fmt.Errorf("insert comment: %w", err)
	}
	return comment, nil
}

func (r *CommentRepository) ListByPost(ctx context.Context, postID int64, before *model.CommentCursor, limit int) ([]*model.Comment, error) {
	query := `
        SELECT c.id, c.author_id, c.content, c.created_at, c.updated_at
        FROM posts AS p
        LEFT JOIN LATERAL (
            SELECT id, author_id, content, created_at, updated_at
            FROM post_comments
            WHERE post_id = p.id
    `
	args := pgx.NamedArgs{"post_id": postID, "limit": limit}
	if before != nil {
		query += " AND (created_at, id) < (@before_date, @before_id)"
		args["before_date"] = before.CreatedAt
		args["before_id"] = before.CommentID
	}
	query += `
            ORDER BY created_at DESC, id DESC
            LIMIT @limit
        ) AS c ON true
        WHERE p.id = @post_id
        ORDER BY c.created_at DESC, c.id DESC
    `

	rows, err := r.db.Query(ctx, query, args)
	if err != nil {
		return nil, fmt.Errorf("query comment page: %w", err)
	}
	defer rows.Close()

	foundPost := false
	comments := make([]*model.Comment, 0)
	for rows.Next() {
		foundPost = true
		var id, authorID *int64
		var content *string
		var createdAt, updatedAt *time.Time
		if err := rows.Scan(&id, &authorID, &content, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan comment page: %w", err)
		}
		if id != nil {
			comments = append(comments, &model.Comment{
				ID:        *id,
				PostID:    postID,
				AuthorID:  *authorID,
				Content:   *content,
				CreatedAt: createdAt.UTC(),
				UpdatedAt: updatedAt.UTC(),
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read comment page: %w", err)
	}
	if !foundPost {
		return nil, custom_errors.ErrPostNotFound
	}
	return comments, nil
}

func (r *CommentRepository) Update(ctx context.Context, postID, commentID, authorID int64, content string) (*model.Comment, error) {
	const query = `
        UPDATE post_comments
        SET content = @content, updated_at = clock_timestamp()
        WHERE post_id = @post_id AND id = @comment_id AND author_id = @author_id
        RETURNING id, post_id, author_id, content, created_at, updated_at
    `
	args := pgx.NamedArgs{
		"post_id":    postID,
		"comment_id": commentID,
		"author_id":  authorID,
		"content":    content,
	}
	var comment *model.Comment
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if err := lockOwnedComment(ctx, tx, postID, commentID, authorID); err != nil {
			return err
		}
		updated, err := scanComment(tx.QueryRow(ctx, query, args))
		comment = updated
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("update comment: %w", err)
	}
	return comment, nil
}

func (r *CommentRepository) Delete(ctx context.Context, postID, commentID, authorID int64) error {
	const query = `
        DELETE FROM post_comments
        WHERE post_id = @post_id AND id = @comment_id AND author_id = @author_id
    `
	args := pgx.NamedArgs{
		"post_id":    postID,
		"comment_id": commentID,
		"author_id":  authorID,
	}
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if err := lockOwnedComment(ctx, tx, postID, commentID, authorID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, query, args)
		return err
	})
	if err != nil {
		return fmt.Errorf("delete comment: %w", err)
	}
	return nil
}

func lockOwnedComment(ctx context.Context, tx pgx.Tx, postID, commentID, authorID int64) error {
	const query = `
        SELECT author_id FROM post_comments
        WHERE post_id = @post_id AND id = @comment_id
        FOR UPDATE
    `
	args := pgx.NamedArgs{"post_id": postID, "comment_id": commentID}
	var ownerID int64
	err := tx.QueryRow(ctx, query, args).Scan(&ownerID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return comment_repository.ErrCommentNotFound
	case err != nil:
		return err
	case ownerID != authorID:
		return custom_errors.ErrForbidden
	default:
		return nil
	}
}

func scanComment(row pgx.Row) (*model.Comment, error) {
	var comment model.Comment
	if err := row.Scan(&comment.ID, &comment.PostID, &comment.AuthorID, &comment.Content, &comment.CreatedAt, &comment.UpdatedAt); err != nil {
		return nil, err
	}
	comment.CreatedAt = comment.CreatedAt.UTC()
	comment.UpdatedAt = comment.UpdatedAt.UTC()
	return &comment, nil
}
