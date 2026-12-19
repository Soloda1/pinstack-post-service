package post_grpc

import (
	"context"
	"errors"
	"log/slog"

	model "pinstack-post-service/internal/domain/models"
	ports "pinstack-post-service/internal/domain/ports/output"

	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
)

type likeService interface {
	Set(ctx context.Context, postID, userID int64) error
	Remove(ctx context.Context, postID, userID int64) error
	Get(ctx context.Context, postID, viewerID int64) (model.PostLikeSummary, error)
	Summaries(ctx context.Context, postIDs []int64, viewerID int64) (map[int64]model.PostLikeSummary, error)
}

type LikesHandler struct {
	likes likeService
	log   ports.Logger
}

func NewLikesHandler(likes likeService, log ports.Logger) *LikesHandler {
	return &LikesHandler{
		likes: likes,
		log:   log,
	}
}

func (h *LikesHandler) SetPostLike(ctx context.Context, req *pb.PostLikeRequest) (*emptypb.Empty, error) {
	if err := h.likes.Set(ctx, req.GetPostId(), req.GetUserId()); err != nil {
		return nil, h.likeError(ctx, "set", err)
	}
	return &emptypb.Empty{}, nil
}

func (h *LikesHandler) RemovePostLike(ctx context.Context, req *pb.PostLikeRequest) (*emptypb.Empty, error) {
	if err := h.likes.Remove(ctx, req.GetPostId(), req.GetUserId()); err != nil {
		return nil, h.likeError(ctx, "remove", err)
	}
	return &emptypb.Empty{}, nil
}

func (h *LikesHandler) GetPostLike(ctx context.Context, req *pb.PostLikeRequest) (*pb.PostLikeSummary, error) {
	if req.GetUserId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid user ID")
	}
	summary, err := h.likes.Get(ctx, req.GetPostId(), req.GetUserId())
	if err != nil {
		return nil, h.likeError(ctx, "get", err)
	}
	return &pb.PostLikeSummary{LikesCount: summary.Count, LikedByMe: summary.LikedByViewer}, nil
}

func (h *LikesHandler) likeError(ctx context.Context, operation string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return status.FromContextError(ctxErr).Err()
	}
	switch {
	case errors.Is(err, custom_errors.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, "invalid post like request")
	case errors.Is(err, custom_errors.ErrPostNotFound):
		return status.Error(codes.NotFound, "post not found")
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, context.Canceled.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, context.DeadlineExceeded.Error())
	default:
		h.log.Error("Post like operation failed", slog.String("operation", operation))
		return status.Error(codes.Internal, "post like operation failed")
	}
}

func (h *LikesHandler) addLikeCount(ctx context.Context, post *pb.Post) (*pb.Post, error) {
	summary, err := h.likes.Get(ctx, post.GetId(), 0)
	if err != nil {
		return nil, h.likeError(ctx, "get_post_count", err)
	}
	post.LikesCount = proto.Int64(summary.Count)
	return post, nil
}

func (h *LikesHandler) addPublicLikeCounts(ctx context.Context, response *pb.ListPostsResponse) (*pb.ListPostsResponse, error) {
	ids := make([]int64, len(response.Posts))
	for i, post := range response.Posts {
		ids[i] = post.GetId()
	}
	summaries, err := h.likes.Summaries(ctx, ids, 0)
	if err != nil {
		return nil, h.likeError(ctx, "list_post_counts", err)
	}
	visible := response.Posts[:0]
	for _, post := range response.Posts {
		if summary, exists := summaries[post.GetId()]; exists {
			post.LikesCount = proto.Int64(summary.Count)
			visible = append(visible, post)
		}
	}
	response.Posts = visible
	return response, nil
}

func (h *LikesHandler) addFeedLikes(ctx context.Context, response *pb.ListPostsByAuthorsResponse, viewerID int64) (*pb.ListPostsByAuthorsResponse, error) {
	ids := make([]int64, len(response.Posts))
	for i, item := range response.Posts {
		ids[i] = item.GetPost().GetId()
	}
	summaries, err := h.likes.Summaries(ctx, ids, viewerID)
	if err != nil {
		return nil, h.likeError(ctx, "list_feed_likes", err)
	}
	visible := response.Posts[:0]
	for _, item := range response.Posts {
		if summary, exists := summaries[item.GetPost().GetId()]; exists {
			item.Post.LikesCount = proto.Int64(summary.Count)
			if viewerID != 0 {
				item.LikedByMe = proto.Bool(summary.LikedByViewer)
			}
			visible = append(visible, item)
		}
	}
	response.Posts = visible
	return response, nil
}
