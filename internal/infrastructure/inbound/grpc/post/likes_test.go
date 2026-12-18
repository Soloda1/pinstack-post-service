package post_grpc_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	like_service "pinstack-post-service/internal/application/service/like"
	post_service "pinstack-post-service/internal/application/service/post"
	model "pinstack-post-service/internal/domain/models"
	like_repository "pinstack-post-service/internal/domain/ports/output/like"
	"pinstack-post-service/internal/infrastructure/config"
	post_grpc "pinstack-post-service/internal/infrastructure/inbound/grpc/post"
	"pinstack-post-service/internal/infrastructure/logger"
	redis_cache "pinstack-post-service/internal/infrastructure/outbound/cache/redis"
	prometheus_metrics "pinstack-post-service/internal/infrastructure/outbound/metrics/prometheus"
	postgres "pinstack-post-service/internal/infrastructure/outbound/repository/like/postgres"
	post_mock "pinstack-post-service/mocks/post"

	"github.com/jackc/pgx/v5"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestLikeRPCAndPostPages(t *testing.T) {
	ctx, db := openLikeRPCDatabase(t)
	first := addPostRPCFixture(t, ctx, db)
	second := addPostRPCFixture(t, ctx, db)
	page := []*model.PostDetailed{
		{Post: &model.Post{ID: second, AuthorID: 10}},
		{Post: &model.Post{ID: first, AuthorID: 10}},
	}
	timestamp := time.Date(2026, 12, 1, 0, 0, 0, 123456000, time.UTC)
	next := &model.PostCursor{PostID: first, CreatedAt: timestamp}
	posts := post_mock.NewService(t)
	posts.On("ListPosts", mock.Anything, mock.Anything).Return(page, len(page), nil)
	posts.On("ListPostsByAuthors", mock.Anything, []int64{10}, (*model.PostCursor)(nil), 2).Return(page, next, nil)
	repo := &countedLikeReads{Repository: postgres.NewLikeRepository(db)}
	service := like_service.NewService(repo)
	client := startPostRPCServer(t, post_grpc.NewPostGRPCService(posts, nil, service, logger.New("test")))

	actor := &pb.PostLikeRequest{PostId: first, UserId: 21}
	otherActor := &pb.PostLikeRequest{PostId: first, UserId: 22}
	invalid := &pb.PostLikeRequest{PostId: first}
	_, err := client.SetPostLike(ctx, invalid)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = client.RemovePostLike(ctx, &pb.PostLikeRequest{PostId: -1, UserId: 21})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = client.GetPostLike(ctx, invalid)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	empty, err := client.GetPostLike(ctx, actor)
	require.NoError(t, err)
	require.Zero(t, empty.GetLikesCount())
	require.False(t, empty.GetLikedByMe())

	for range 2 {
		_, err := client.SetPostLike(ctx, actor)
		require.NoError(t, err)
	}
	state, err := client.GetPostLike(ctx, actor)
	require.NoError(t, err)
	require.Equal(t, int64(1), state.GetLikesCount())
	require.True(t, state.GetLikedByMe())
	state, err = client.GetPostLike(ctx, otherActor)
	require.NoError(t, err)
	require.Equal(t, int64(1), state.GetLikesCount())
	require.False(t, state.GetLikedByMe())

	before := repo.reads.Load()
	listed, err := client.ListPosts(ctx, &pb.ListPostsRequest{})
	require.NoError(t, err)
	require.Equal(t, before+1, repo.reads.Load())
	require.Len(t, listed.GetPosts(), 2)
	require.Equal(t, second, listed.GetPosts()[0].GetId())
	require.NotNil(t, listed.GetPosts()[0].LikesCount)
	require.Zero(t, listed.GetPosts()[0].GetLikesCount())
	require.Equal(t, first, listed.GetPosts()[1].GetId())
	require.Equal(t, int64(1), listed.GetPosts()[1].GetLikesCount())

	feedRequest := &pb.ListPostsByAuthorsRequest{AuthorIds: []int64{10}, Limit: 2, ViewerId: proto.Int64(21)}
	before = repo.reads.Load()
	feed, err := client.ListPostsByAuthors(ctx, feedRequest)
	require.NoError(t, err)
	require.Equal(t, before+1, repo.reads.Load())
	require.Len(t, feed.GetPosts(), 2)
	require.Equal(t, second, feed.GetPosts()[0].GetPost().GetId())
	require.NotNil(t, feed.GetPosts()[0].LikedByMe)
	require.False(t, feed.GetPosts()[0].GetLikedByMe())
	require.Equal(t, first, feed.GetPosts()[1].GetPost().GetId())
	require.Equal(t, int64(1), feed.GetPosts()[1].GetPost().GetLikesCount())
	require.True(t, feed.GetPosts()[1].GetLikedByMe())
	require.Equal(t, first, feed.GetNextCursor().GetPostId())
	require.Equal(t, timestamp, feed.GetNextCursor().GetCreatedAt().AsTime())

	feedRequest.ViewerId = proto.Int64(22)
	feed, err = client.ListPostsByAuthors(ctx, feedRequest)
	require.NoError(t, err)
	require.NotNil(t, feed.GetPosts()[1].LikedByMe)
	require.False(t, feed.GetPosts()[1].GetLikedByMe())
	feedRequest.ViewerId = nil
	feed, err = client.ListPostsByAuthors(ctx, feedRequest)
	require.NoError(t, err)
	require.Nil(t, feed.GetPosts()[1].LikedByMe)
	require.Equal(t, int64(1), feed.GetPosts()[1].GetPost().GetLikesCount())
	feedRequest.ViewerId = proto.Int64(0)
	_, err = client.ListPostsByAuthors(ctx, feedRequest)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = client.SetPostLike(ctx, otherActor)
	require.NoError(t, err)
	for range 2 {
		_, err = client.RemovePostLike(ctx, actor)
		require.NoError(t, err)
	}
	state, err = client.GetPostLike(ctx, otherActor)
	require.NoError(t, err)
	require.Equal(t, int64(1), state.GetLikesCount())
	require.True(t, state.GetLikedByMe())

	// The fixture still returns the earlier page while the second SQL read sees the deletion.
	_, err = db.Exec(ctx, "DELETE FROM posts WHERE id = $1", first)
	require.NoError(t, err)
	_, err = client.GetPostLike(ctx, actor)
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = client.SetPostLike(ctx, actor)
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = client.RemovePostLike(ctx, actor)
	require.Equal(t, codes.NotFound, status.Code(err))
	feedRequest.ViewerId = proto.Int64(21)
	feed, err = client.ListPostsByAuthors(ctx, feedRequest)
	require.NoError(t, err)
	require.Len(t, feed.GetPosts(), 1)
	require.Equal(t, second, feed.GetPosts()[0].GetPost().GetId())
	require.Equal(t, first, feed.GetNextCursor().GetPostId())
}

func TestGetPostLikesOnRedisHit(t *testing.T) {
	redisPort := os.Getenv("POST_TEST_REDIS_PORT")
	if redisPort == "" {
		t.Skip("POST_TEST_REDIS_PORT is required for the Redis test")
	}
	port, err := strconv.Atoi(redisPort)
	require.NoError(t, err)
	ctx, db := openLikeRPCDatabase(t)
	postID := time.Now().UnixNano()
	_, err = db.Exec(ctx, "INSERT INTO posts (id, author_id, title) OVERRIDING SYSTEM VALUE VALUES ($1, 10, 'Post')", postID)
	require.NoError(t, err)

	log := logger.New("test")
	metrics := prometheus_metrics.NewPrometheusMetricsProvider()
	redis, err := redis_cache.NewClient(config.Redis{Address: "127.0.0.1", Port: port}, log)
	require.NoError(t, err)
	t.Cleanup(func() { _ = redis.Close() })
	postCache := redis_cache.NewPostCache(redis, log, metrics)
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, postCache.DeletePost(cleanupCtx, postID))
	})
	posts := post_mock.NewService(t)
	posts.On("GetPostByID", mock.Anything, postID).Return(&model.PostDetailed{
		Post: &model.Post{ID: postID, AuthorID: 10, Title: "Post"},
	}, nil).Once()
	cachedPosts := post_service.NewPostServiceCacheDecorator(posts, redis_cache.NewUserCache(redis, log, metrics), postCache, log, metrics)
	likes := like_service.NewService(postgres.NewLikeRepository(db))
	client := startPostRPCServer(t, post_grpc.NewPostGRPCService(cachedPosts, nil, likes, log))
	get := &pb.GetPostRequest{Id: postID}
	actor := &pb.PostLikeRequest{PostId: postID, UserId: 21}

	post, err := client.GetPost(ctx, get)
	require.NoError(t, err)
	require.NotNil(t, post.LikesCount)
	require.Zero(t, post.GetLikesCount())
	_, err = postCache.GetPost(ctx, postID)
	require.NoError(t, err)

	_, err = client.SetPostLike(ctx, actor)
	require.NoError(t, err)
	post, err = client.GetPost(ctx, get)
	require.NoError(t, err)
	require.Equal(t, int64(1), post.GetLikesCount())
	_, err = client.RemovePostLike(ctx, actor)
	require.NoError(t, err)
	post, err = client.GetPost(ctx, get)
	require.NoError(t, err)
	require.NotNil(t, post.LikesCount)
	require.Zero(t, post.GetLikesCount())

	_, err = db.Exec(ctx, "DELETE FROM posts WHERE id = $1", postID)
	require.NoError(t, err)
	_, err = postCache.GetPost(ctx, postID)
	require.NoError(t, err)
	_, err = client.GetPost(ctx, get)
	require.Equal(t, codes.NotFound, status.Code(err))
}

type countedLikeReads struct {
	like_repository.Repository
	reads atomic.Int64
}

func (r *countedLikeReads) Summaries(ctx context.Context, postIDs []int64, viewerID int64) (map[int64]model.PostLikeSummary, error) {
	r.reads.Add(1)
	return r.Repository.Summaries(ctx, postIDs, viewerID)
}

func openLikeRPCDatabase(t *testing.T) (context.Context, *pgx.Conn) {
	t.Helper()
	ctx, db := openPostRPCDatabase(t)
	sql, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "migrations", "000003_create_post_likes.up.sql"))
	require.NoError(t, err)
	_, err = db.Exec(ctx, string(sql))
	require.NoError(t, err)
	return ctx, db
}
