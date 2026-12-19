package post_grpc_test

import (
	"context"
	"testing"
	"time"

	like_service "pinstack-post-service/internal/application/service/like"
	post_service "pinstack-post-service/internal/application/service/post"
	model "pinstack-post-service/internal/domain/models"
	"pinstack-post-service/internal/domain/ports/output/cache"
	post_grpc "pinstack-post-service/internal/infrastructure/inbound/grpc/post"
	"pinstack-post-service/internal/infrastructure/logger"
	prometheus_metrics "pinstack-post-service/internal/infrastructure/outbound/metrics/prometheus"
	post_mock "pinstack-post-service/mocks/post"

	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type likeRepositoryMock struct {
	mock.Mock
}

func (m *likeRepositoryMock) Set(ctx context.Context, postID, userID int64) error {
	return m.Called(ctx, postID, userID).Error(0)
}

func (m *likeRepositoryMock) Remove(ctx context.Context, postID, userID int64) error {
	return m.Called(ctx, postID, userID).Error(0)
}

func (m *likeRepositoryMock) Summaries(ctx context.Context, postIDs []int64, viewerID int64) (map[int64]model.PostLikeSummary, error) {
	args := m.Called(ctx, postIDs, viewerID)
	result, _ := args.Get(0).(map[int64]model.PostLikeSummary)
	return result, args.Error(1)
}

func TestPostGRPCService_LikeOperations(t *testing.T) {
	ctx := t.Context()
	repository := new(likeRepositoryMock)
	handler := post_grpc.NewPostGRPCService(nil, nil, like_service.NewService(repository), logger.New("test"))
	request := &pb.PostLikeRequest{PostId: 7, UserId: 21}
	invalid := &pb.PostLikeRequest{PostId: 7}

	_, err := handler.SetPostLike(ctx, invalid)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = handler.RemovePostLike(ctx, invalid)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = handler.GetPostLike(ctx, invalid)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	repository.On("Set", ctx, int64(7), int64(21)).Return(nil).Once()
	_, err = handler.SetPostLike(ctx, request)
	require.NoError(t, err)
	repository.On("Summaries", ctx, []int64{7}, int64(21)).Return(map[int64]model.PostLikeSummary{
		7: {Count: 1, LikedByViewer: true},
	}, nil).Once()
	summary, err := handler.GetPostLike(ctx, request)
	require.NoError(t, err)
	require.EqualValues(t, 1, summary.GetLikesCount())
	require.True(t, summary.GetLikedByMe())

	repository.On("Remove", ctx, int64(7), int64(21)).Return(nil).Once()
	_, err = handler.RemovePostLike(ctx, request)
	require.NoError(t, err)
	repository.On("Summaries", ctx, []int64{7}, int64(21)).Return(map[int64]model.PostLikeSummary{}, nil).Once()
	_, err = handler.GetPostLike(ctx, request)
	require.Equal(t, codes.NotFound, status.Code(err))
	repository.On("Set", ctx, int64(7), int64(21)).Return(custom_errors.ErrPostNotFound).Once()
	_, err = handler.SetPostLike(ctx, request)
	require.Equal(t, codes.NotFound, status.Code(err))
	repository.AssertExpectations(t)
}

func TestPostGRPCService_LikesInPostPages(t *testing.T) {
	ctx := t.Context()
	posts := post_mock.NewService(t)
	repository := new(likeRepositoryMock)
	handler := post_grpc.NewPostGRPCService(posts, nil, like_service.NewService(repository), logger.New("test"))
	page := []*model.PostDetailed{
		{Post: &model.Post{ID: 8, AuthorID: 10}},
		{Post: &model.Post{ID: 7, AuthorID: 10}},
	}
	stamp := time.Date(2026, 12, 1, 0, 0, 0, 123456000, time.UTC)
	cursor := &model.PostCursor{PostID: 7, CreatedAt: stamp}
	posts.On("ListPosts", ctx, mock.Anything).Return(page, len(page), nil).Once()
	posts.On("ListPostsByAuthors", ctx, []int64{10}, (*model.PostCursor)(nil), 2).Return(page, cursor, nil).Times(3)
	repository.On("Summaries", ctx, []int64{8, 7}, int64(0)).Return(map[int64]model.PostLikeSummary{
		8: {}, 7: {Count: 1},
	}, nil).Twice()
	repository.On("Summaries", ctx, []int64{8, 7}, int64(21)).Return(map[int64]model.PostLikeSummary{
		8: {}, 7: {Count: 1, LikedByViewer: true},
	}, nil).Once()
	repository.On("Summaries", ctx, []int64{8, 7}, int64(21)).Return(map[int64]model.PostLikeSummary{
		8: {},
	}, nil).Once()

	list, err := handler.ListPosts(ctx, &pb.ListPostsRequest{})
	require.NoError(t, err)
	require.Len(t, list.GetPosts(), 2)
	require.NotNil(t, list.GetPosts()[0].LikesCount)
	require.Zero(t, list.GetPosts()[0].GetLikesCount())
	require.EqualValues(t, 1, list.GetPosts()[1].GetLikesCount())

	request := &pb.ListPostsByAuthorsRequest{AuthorIds: []int64{10}, Limit: 2}
	feed, err := handler.ListPostsByAuthors(ctx, request)
	require.NoError(t, err)
	require.Len(t, feed.GetPosts(), 2)
	require.Nil(t, feed.GetPosts()[1].LikedByMe)
	request.ViewerId = proto.Int64(21)
	feed, err = handler.ListPostsByAuthors(ctx, request)
	require.NoError(t, err)
	require.Len(t, feed.GetPosts(), 2)
	require.NotNil(t, feed.GetPosts()[0].LikedByMe)
	require.False(t, feed.GetPosts()[0].GetLikedByMe())
	require.True(t, feed.GetPosts()[1].GetLikedByMe())
	require.Equal(t, stamp, feed.GetNextCursor().GetCreatedAt().AsTime())

	feed, err = handler.ListPostsByAuthors(ctx, request)
	require.NoError(t, err)
	require.Len(t, feed.GetPosts(), 1)
	require.EqualValues(t, 8, feed.GetPosts()[0].GetPost().GetId())
	require.EqualValues(t, 7, feed.GetNextCursor().GetPostId())
	repository.AssertExpectations(t)
}

type postCacheStub struct {
	cache.PostCache
	post *model.PostDetailed
}

func (s postCacheStub) GetPost(_ context.Context, _ int64) (*model.PostDetailed, error) {
	return s.post, nil
}

func TestPostGRPCService_ReadsLikesWhenPostIsCached(t *testing.T) {
	ctx := t.Context()
	log := logger.New("test")
	cached := postCacheStub{post: &model.PostDetailed{Post: &model.Post{ID: 7, AuthorID: 10}}}
	posts := post_service.NewPostServiceCacheDecorator(nil, nil, cached, log, prometheus_metrics.NewPrometheusMetricsProvider())
	repository := new(likeRepositoryMock)
	handler := post_grpc.NewPostGRPCService(posts, nil, like_service.NewService(repository), log)
	repository.On("Summaries", ctx, []int64{7}, int64(0)).Return(map[int64]model.PostLikeSummary{7: {}}, nil).Once()
	repository.On("Summaries", ctx, []int64{7}, int64(0)).Return(map[int64]model.PostLikeSummary{7: {Count: 1}}, nil).Once()
	repository.On("Summaries", ctx, []int64{7}, int64(0)).Return(map[int64]model.PostLikeSummary{}, nil).Once()

	request := &pb.GetPostRequest{Id: 7}
	post, err := handler.GetPost(ctx, request)
	require.NoError(t, err)
	require.NotNil(t, post.LikesCount)
	require.Zero(t, post.GetLikesCount())
	post, err = handler.GetPost(ctx, request)
	require.NoError(t, err)
	require.EqualValues(t, 1, post.GetLikesCount())
	_, err = handler.GetPost(ctx, request)
	require.Equal(t, codes.NotFound, status.Code(err))
	repository.AssertExpectations(t)
}
