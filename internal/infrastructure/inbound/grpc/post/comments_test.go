package post_grpc_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	comment_service "pinstack-post-service/internal/application/service/comment"
	model "pinstack-post-service/internal/domain/models"
	post_grpc "pinstack-post-service/internal/infrastructure/inbound/grpc/post"
	"pinstack-post-service/internal/infrastructure/logger"

	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type commentRepositoryMock struct {
	mock.Mock
}

func (m *commentRepositoryMock) Create(ctx context.Context, postID, authorID int64, content string) (*model.Comment, error) {
	args := m.Called(ctx, postID, authorID, content)
	result, _ := args.Get(0).(*model.Comment)
	return result, args.Error(1)
}

func (m *commentRepositoryMock) ListByPost(ctx context.Context, postID int64, before *model.CommentCursor, limit int) ([]*model.Comment, error) {
	args := m.Called(ctx, postID, before, limit)
	result, _ := args.Get(0).([]*model.Comment)
	return result, args.Error(1)
}

func (m *commentRepositoryMock) Update(ctx context.Context, postID, commentID, authorID int64, content string) (*model.Comment, error) {
	args := m.Called(ctx, postID, commentID, authorID, content)
	result, _ := args.Get(0).(*model.Comment)
	return result, args.Error(1)
}

func (m *commentRepositoryMock) Delete(ctx context.Context, postID, commentID, authorID int64) error {
	return m.Called(ctx, postID, commentID, authorID).Error(0)
}

func TestPostGRPCService_CreateComment(t *testing.T) {
	ctx := t.Context()
	repository := new(commentRepositoryMock)
	handler := post_grpc.NewPostGRPCService(nil, comment_service.NewService(repository), nil, logger.New("test"))
	for _, content := range []string{" \u2003\t ", "te\x00xt", string([]byte{0xff}), strings.Repeat("ж", 2001)} {
		_, err := handler.CreateComment(ctx, &pb.CreateCommentRequest{PostId: 7, AuthorId: 11, Content: content})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
	_, err := handler.CreateComment(ctx, &pb.CreateCommentRequest{PostId: 7, Content: "Missing actor"})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	stamp := time.Date(2026, 1, 2, 3, 4, 5, 654321000, time.UTC)
	content := strings.Repeat("я", 2000)
	repository.On("Create", ctx, int64(7), int64(11), content).Return(&model.Comment{
		ID: 2, PostID: 7, AuthorID: 11, Content: content, CreatedAt: stamp, UpdatedAt: stamp,
	}, nil).Once()
	result, err := handler.CreateComment(ctx, &pb.CreateCommentRequest{PostId: 7, AuthorId: 11, Content: "  " + content + "\u2003"})
	require.NoError(t, err)
	require.Equal(t, int64(2), result.GetId())
	require.Equal(t, int64(11), result.GetAuthorId())
	require.Equal(t, content, result.GetContent())
	require.Equal(t, stamp, result.GetCreatedAt().AsTime())
	require.Equal(t, stamp, result.GetUpdatedAt().AsTime())
	repository.AssertExpectations(t)
}

func TestPostGRPCService_ListComments(t *testing.T) {
	ctx := t.Context()
	repository := new(commentRepositoryMock)
	handler := post_grpc.NewPostGRPCService(nil, comment_service.NewService(repository), nil, logger.New("test"))
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 654321000, time.UTC)
	first := &model.Comment{ID: 2, PostID: 7, AuthorID: 11, CreatedAt: stamp, UpdatedAt: stamp}
	older := &model.Comment{ID: 1, PostID: 7, AuthorID: 12, CreatedAt: stamp, UpdatedAt: stamp}
	repository.On("ListByPost", ctx, int64(7), (*model.CommentCursor)(nil), 2).Return([]*model.Comment{first, older}, nil).Once()
	firstPage, err := handler.ListComments(ctx, &pb.ListCommentsRequest{PostId: 7, Limit: 1})
	require.NoError(t, err)
	require.Len(t, firstPage.GetComments(), 1)
	cursor := firstPage.GetNextCursor()
	require.NotNil(t, cursor)
	require.Equal(t, int64(7), cursor.GetPostId())
	require.Equal(t, int64(2), cursor.GetCommentId())
	require.Equal(t, stamp, cursor.GetCreatedAt().AsTime())

	repository.On("ListByPost", ctx, int64(7), &model.CommentCursor{
		PostID: 7, CommentID: 2, CreatedAt: stamp,
	}, 2).Return([]*model.Comment{older}, nil).Once()
	lastPage, err := handler.ListComments(ctx, &pb.ListCommentsRequest{PostId: 7, Limit: 1, Before: cursor})
	require.NoError(t, err)
	require.Len(t, lastPage.GetComments(), 1)
	require.Equal(t, int64(1), lastPage.GetComments()[0].GetId())
	require.Nil(t, lastPage.GetNextCursor())

	for _, request := range []*pb.ListCommentsRequest{
		{PostId: 8, Limit: 1, Before: cursor},
		{PostId: 7, Limit: 101},
		{PostId: 7, Limit: 1, Before: &pb.CommentCursor{PostId: 7, CommentId: 2}},
		{PostId: 7, Limit: 1, Before: &pb.CommentCursor{PostId: 7, CommentId: 2, CreatedAt: &timestamppb.Timestamp{Nanos: -1}}},
	} {
		_, err := handler.ListComments(ctx, request)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
	repository.AssertExpectations(t)
}

func TestPostGRPCService_ChangeComment(t *testing.T) {
	ctx := t.Context()
	repository := new(commentRepositoryMock)
	handler := post_grpc.NewPostGRPCService(nil, comment_service.NewService(repository), nil, logger.New("test"))
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 654321000, time.UTC)
	repository.On("Update", ctx, int64(7), int64(2), int64(11), "Edited").Return(&model.Comment{
		ID: 2, PostID: 7, AuthorID: 11, Content: "Edited", CreatedAt: stamp, UpdatedAt: stamp.Add(time.Second),
	}, nil).Once()
	repository.On("Update", ctx, int64(7), int64(2), int64(12), "Edited").Return(nil, custom_errors.ErrForbidden).Once()
	repository.On("Delete", ctx, int64(7), int64(2), int64(11)).Return(nil).Once()
	repository.On("Delete", ctx, int64(7), int64(2), int64(12)).Return(custom_errors.ErrForbidden).Once()

	result, err := handler.UpdateComment(ctx, &pb.UpdateCommentRequest{PostId: 7, CommentId: 2, AuthorId: 11, Content: " Edited "})
	require.NoError(t, err)
	require.Equal(t, "Edited", result.GetContent())
	require.Equal(t, stamp, result.GetCreatedAt().AsTime())
	require.Equal(t, stamp.Add(time.Second), result.GetUpdatedAt().AsTime())
	_, err = handler.UpdateComment(ctx, &pb.UpdateCommentRequest{PostId: 7, CommentId: 2, AuthorId: 12, Content: "Edited"})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = handler.DeleteComment(ctx, &pb.DeleteCommentRequest{PostId: 7, CommentId: 2, AuthorId: 12})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = handler.DeleteComment(ctx, &pb.DeleteCommentRequest{PostId: 7, CommentId: 2, AuthorId: 11})
	require.NoError(t, err)
	repository.AssertExpectations(t)
}

func TestPostGRPCService_SanitizesCommentError(t *testing.T) {
	ctx := t.Context()
	var output bytes.Buffer
	log := &logger.Logger{Logger: slog.New(slog.NewTextHandler(&output, nil))}
	repository := new(commentRepositoryMock)
	repository.On("Create", ctx, int64(1), int64(2), "sensitive-test-comment").
		Return(nil, errors.New("database diagnostic: sensitive-test-comment")).Once()
	handler := post_grpc.NewPostGRPCService(nil, comment_service.NewService(repository), nil, log)
	_, err := handler.CreateComment(ctx, &pb.CreateCommentRequest{PostId: 1, AuthorId: 2, Content: "sensitive-test-comment"})
	require.Equal(t, codes.Internal, status.Code(err))
	require.NotContains(t, err.Error(), "sensitive-test-comment")
	require.Contains(t, output.String(), "Comment operation failed")
	require.NotContains(t, output.String(), "sensitive-test-comment")
	repository.AssertExpectations(t)
}
