package post_grpc

import (
	"context"
	"errors"
	"log/slog"

	model "pinstack-post-service/internal/domain/models"

	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

type likeService interface {
	Set(ctx context.Context, postID, userID int64) error
	Remove(ctx context.Context, postID, userID int64) error
	Get(ctx context.Context, postID, viewerID int64) (model.PostLikeSummary, error)
	Summaries(ctx context.Context, postIDs []int64, viewerID int64) (map[int64]model.PostLikeSummary, error)
}

func (s *PostGRPCService) SetPostLike(ctx context.Context, req *pb.PostLikeRequest) (*emptypb.Empty, error) {
	if err := s.likes.Set(ctx, req.GetPostId(), req.GetUserId()); err != nil {
		return nil, s.likeError(ctx, "set", err)
	}
	return &emptypb.Empty{}, nil
}

func (s *PostGRPCService) RemovePostLike(ctx context.Context, req *pb.PostLikeRequest) (*emptypb.Empty, error) {
	if err := s.likes.Remove(ctx, req.GetPostId(), req.GetUserId()); err != nil {
		return nil, s.likeError(ctx, "remove", err)
	}
	return &emptypb.Empty{}, nil
}

func (s *PostGRPCService) GetPostLike(ctx context.Context, req *pb.PostLikeRequest) (*pb.PostLikeSummary, error) {
	if req.GetUserId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid user ID")
	}
	summary, err := s.likes.Get(ctx, req.GetPostId(), req.GetUserId())
	if err != nil {
		return nil, s.likeError(ctx, "get", err)
	}
	return &pb.PostLikeSummary{LikesCount: summary.Count, LikedByMe: summary.LikedByViewer}, nil
}

func (s *PostGRPCService) likeError(ctx context.Context, operation string, err error) error {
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
		s.log.Error("Post like operation failed", slog.String("operation", operation))
		return status.Error(codes.Internal, "post like operation failed")
	}
}
