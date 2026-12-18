package post_grpc_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	comment_service "pinstack-post-service/internal/application/service/comment"
	model "pinstack-post-service/internal/domain/models"
	repository "pinstack-post-service/internal/domain/ports/output/comment"
	post_grpc "pinstack-post-service/internal/infrastructure/inbound/grpc/post"
	"pinstack-post-service/internal/infrastructure/logger"
	postgres "pinstack-post-service/internal/infrastructure/outbound/repository/comment/postgres"

	"github.com/jackc/pgx/v5"
	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestCommentRPCWithPostgres(t *testing.T) {
	ctx, db := openCommentRPCDatabase(t)

	postID := addCommentRPCPost(t, ctx, db)
	otherPostID := addCommentRPCPost(t, ctx, db)
	service := comment_service.NewService(postgres.NewCommentRepository(db))
	client := startCommentRPCServer(t, post_grpc.NewPostGRPCService(nil, service, logger.New("test")))

	empty, err := client.ListComments(ctx, &pb.ListCommentsRequest{PostId: postID, Limit: 20})
	require.NoError(t, err)
	require.Empty(t, empty.GetComments())
	require.Nil(t, empty.GetNextCursor())

	for _, content := range []string{"\u2003\t\n", "te\x00xt", strings.Repeat("ж", 2001)} {
		_, err := client.CreateComment(ctx, &pb.CreateCommentRequest{PostId: postID, AuthorId: 11, Content: content})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
	_, err = client.CreateComment(ctx, &pb.CreateCommentRequest{PostId: postID, Content: "Missing actor"})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = service.CreateComment(ctx, postID, 11, string([]byte{0xff}))
	require.ErrorIs(t, err, custom_errors.ErrInvalidInput)

	first, err := client.CreateComment(ctx, &pb.CreateCommentRequest{PostId: postID, AuthorId: 11, Content: "\u2003 Первый комментарий \n"})
	require.NoError(t, err)
	require.Equal(t, "Первый комментарий", first.GetContent())
	require.Equal(t, int64(11), first.GetAuthorId())
	require.Equal(t, postID, first.GetPostId())
	require.NoError(t, first.GetCreatedAt().CheckValid())
	require.Equal(t, first.GetCreatedAt().AsTime(), first.GetUpdatedAt().AsTime())

	maxText := strings.Repeat("я", 2000)
	second, err := client.CreateComment(ctx, &pb.CreateCommentRequest{PostId: postID, AuthorId: 12, Content: maxText})
	require.NoError(t, err)
	require.Equal(t, maxText, second.GetContent())

	stamp := time.Date(2026, 1, 2, 3, 4, 5, 654321000, time.UTC)
	_, err = db.Exec(ctx, "UPDATE post_comments SET created_at = $1, updated_at = $1 WHERE post_id = $2", stamp, postID)
	require.NoError(t, err)
	page, err := client.ListComments(ctx, &pb.ListCommentsRequest{PostId: postID, Limit: 1})
	require.NoError(t, err)
	require.Len(t, page.GetComments(), 1)
	require.Equal(t, second.GetId(), page.GetComments()[0].GetId())
	cursor := page.GetNextCursor()
	require.NotNil(t, cursor)
	require.Equal(t, postID, cursor.GetPostId())
	require.Equal(t, second.GetId(), cursor.GetCommentId())
	require.Equal(t, stamp, cursor.GetCreatedAt().AsTime())

	for _, invalid := range []*pb.ListCommentsRequest{
		{PostId: otherPostID, Limit: 1, Before: cursor},
		{PostId: postID, Limit: 101},
		{PostId: postID, Limit: 0},
		{PostId: postID, Limit: 1, Before: &pb.CommentCursor{PostId: postID, CommentId: 1}},
		{PostId: postID, Limit: 1, Before: &pb.CommentCursor{PostId: postID, CommentId: 1, CreatedAt: &timestamppb.Timestamp{Nanos: -1}}},
	} {
		_, err := client.ListComments(ctx, invalid)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	_, err = client.UpdateComment(ctx, &pb.UpdateCommentRequest{PostId: postID, CommentId: first.GetId(), AuthorId: 12, Content: "Чужая правка"})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = client.DeleteComment(ctx, &pb.DeleteCommentRequest{PostId: postID, CommentId: first.GetId(), AuthorId: 12})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = client.UpdateComment(ctx, &pb.UpdateCommentRequest{PostId: otherPostID, CommentId: first.GetId(), AuthorId: 11, Content: "Неверная публикация"})
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = client.UpdateComment(ctx, &pb.UpdateCommentRequest{PostId: postID, CommentId: first.GetId(), AuthorId: 11, Content: " \n "})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	edited, err := client.UpdateComment(ctx, &pb.UpdateCommentRequest{PostId: postID, CommentId: first.GetId(), AuthorId: 11, Content: "  Исправленный текст  "})
	require.NoError(t, err)
	require.Equal(t, first.GetId(), edited.GetId())
	require.Equal(t, "Исправленный текст", edited.GetContent())
	require.Equal(t, stamp, edited.GetCreatedAt().AsTime())
	require.True(t, edited.GetUpdatedAt().AsTime().After(stamp))

	_, err = client.DeleteComment(ctx, &pb.DeleteCommentRequest{PostId: postID, CommentId: second.GetId(), AuthorId: 12})
	require.NoError(t, err)
	remaining, err := client.ListComments(ctx, &pb.ListCommentsRequest{PostId: postID, Limit: 1, Before: cursor})
	require.NoError(t, err)
	require.Len(t, remaining.GetComments(), 1)
	require.Equal(t, edited.GetId(), remaining.GetComments()[0].GetId())
	require.Equal(t, edited.GetContent(), remaining.GetComments()[0].GetContent())
	require.Nil(t, remaining.GetNextCursor())

	_, err = db.Exec(ctx, "DELETE FROM posts WHERE id = $1", postID)
	require.NoError(t, err)
	_, err = client.ListComments(ctx, &pb.ListCommentsRequest{PostId: postID, Limit: 1})
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = client.CreateComment(ctx, &pb.CreateCommentRequest{PostId: postID, AuthorId: 11, Content: "Публикация удалена"})
	require.Equal(t, codes.NotFound, status.Code(err))
}

func TestCommentRPCSanitizesInternalError(t *testing.T) {
	var output bytes.Buffer
	log := &logger.Logger{Logger: slog.New(slog.NewTextHandler(&output, nil))}
	svc := comment_service.NewService(commentCreateFailure{})
	server := post_grpc.NewPostGRPCService(nil, svc, log)
	_, err := server.CreateComment(context.Background(), &pb.CreateCommentRequest{PostId: 1, AuthorId: 2, Content: "sensitive-test-comment"})
	require.Equal(t, codes.Internal, status.Code(err))
	require.NotContains(t, err.Error(), "sensitive-test-comment")
	require.Contains(t, output.String(), "Comment operation failed")
	require.NotContains(t, output.String(), "sensitive-test-comment")
}

type commentCreateFailure struct {
	repository.Repository
}

func (commentCreateFailure) Create(_ context.Context, _, _ int64, content string) (*model.Comment, error) {
	return nil, errors.New("database diagnostic: " + content)
}

func openCommentRPCDatabase(t *testing.T) (context.Context, *pgx.Conn) {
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

	schema := pgx.Identifier{fmt.Sprintf("comment_rpc_test_%d", time.Now().UnixNano())}.Sanitize()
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
	for _, name := range []string{"000001_init_post_service_tables.up.sql", "000002_create_post_comments.up.sql"} {
		sql, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "migrations", name))
		require.NoError(t, err)
		_, err = conn.Exec(ctx, string(sql))
		require.NoError(t, err)
	}
	return ctx, conn
}

func addCommentRPCPost(t *testing.T, ctx context.Context, db *pgx.Conn) int64 {
	t.Helper()
	var postID int64
	require.NoError(t, db.QueryRow(ctx, "INSERT INTO posts (author_id, title) VALUES (10, 'Post') RETURNING id").Scan(&postID))
	return postID
}

func startCommentRPCServer(t *testing.T, service pb.PostServiceServer) pb.PostServiceClient {
	t.Helper()
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	pb.RegisterPostServiceServer(server, service)
	t.Cleanup(server.Stop)
	go func() { _ = server.Serve(listener) }()

	conn, err := grpc.NewClient("passthrough:///comments-test",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return pb.NewPostServiceClient(conn)
}
