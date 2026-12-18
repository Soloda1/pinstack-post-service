package post_grpc_test

import (
	"context"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	model "pinstack-post-service/internal/domain/models"
	post_grpc "pinstack-post-service/internal/infrastructure/inbound/grpc/post"
	"pinstack-post-service/internal/infrastructure/logger"
	postmock "pinstack-post-service/mocks/post"
)

func TestListPostsByAuthorsHandler(t *testing.T) {
	ctx := context.Background()
	created := time.Date(2026, 12, 1, 10, 0, 0, 560000, time.UTC)
	cursor := &model.PostCursor{CreatedAt: created, PostID: 42}
	request := &pb.ListPostsByAuthorsRequest{
		AuthorIds: []int64{1, 2}, Limit: 2,
		Before: &pb.PostCursor{CreatedAt: timestamppb.New(created), PostId: 42},
	}
	t.Run("returns post fields and optional author data", func(t *testing.T) {
		svc := postmock.NewService(t)
		name := "Author"
		svc.On("ListPostsByAuthors", ctx, request.AuthorIds, cursor, 2).Return(
			[]*model.PostDetailed{
				{Post: &model.Post{ID: 41, AuthorID: 1, Title: "post", CreatedAt: pgtype.Timestamp{Time: created, Valid: true}},
					Author: &model.User{Username: "author", FullName: &name}},
				{Post: &model.Post{ID: 40, AuthorID: 2}},
			}, &model.PostCursor{CreatedAt: created, PostID: 40}, nil).Once()
		handler := post_grpc.NewListPostsByAuthorsHandler(svc, validator.New(), logger.New("test"))

		resp, err := handler.ListPostsByAuthors(ctx, request)

		require.NoError(t, err)
		require.Len(t, resp.GetPosts(), 2)
		require.Equal(t, int64(41), resp.GetPosts()[0].GetPost().GetId())
		require.Equal(t, name, resp.GetPosts()[0].GetAuthor().GetFullName())
		require.Nil(t, resp.GetPosts()[1].GetAuthor())
		require.Equal(t, int64(40), resp.GetNextCursor().GetPostId())
		require.True(t, created.Equal(resp.GetNextCursor().GetCreatedAt().AsTime()))
	})

	for name, badRequest := range map[string]*pb.ListPostsByAuthorsRequest{
		"nil request":              nil,
		"invalid author":           {AuthorIds: []int64{1, 0}, Limit: 2},
		"oversized page":           {AuthorIds: []int64{1}, Limit: 101},
		"missing cursor timestamp": {Limit: 2, Before: &pb.PostCursor{PostId: 1}},
		"invalid cursor timestamp": {Limit: 2, Before: &pb.PostCursor{PostId: 1, CreatedAt: &timestamppb.Timestamp{Nanos: -1}}},
		"invalid cursor ID":        {Limit: 2, Before: &pb.PostCursor{CreatedAt: timestamppb.New(created)}},
	} {
		t.Run(name, func(t *testing.T) {
			svc := postmock.NewService(t)
			handler := post_grpc.NewListPostsByAuthorsHandler(svc, validator.New(), logger.New("test"))
			resp, err := handler.ListPostsByAuthors(ctx, badRequest)
			require.Equal(t, codes.InvalidArgument, status.Code(err))
			require.Nil(t, resp)
			svc.AssertNumberOfCalls(t, "ListPostsByAuthors", 0)
		})
	}

	t.Run("failed page omits all results", func(t *testing.T) {
		svc := postmock.NewService(t)
		svc.On("ListPostsByAuthors", ctx, request.AuthorIds, cursor, 2).
			Return(nil, nil, custom_errors.ErrDatabaseQuery).Once()
		handler := post_grpc.NewListPostsByAuthorsHandler(svc, validator.New(), logger.New("test"))
		resp, err := handler.ListPostsByAuthors(ctx, request)
		require.Equal(t, codes.Internal, status.Code(err))
		require.Nil(t, resp)
	})
}
