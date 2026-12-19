package post_grpc

import (
	"context"
	"errors"
	"log/slog"

	model "pinstack-post-service/internal/domain/models"
	ports "pinstack-post-service/internal/domain/ports/output"
	comment_repository "pinstack-post-service/internal/domain/ports/output/comment"

	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type commentService interface {
	CreateComment(ctx context.Context, postID, authorID int64, content string) (*model.Comment, error)
	ListComments(ctx context.Context, postID int64, before *model.CommentCursor, limit int) ([]*model.Comment, *model.CommentCursor, error)
	UpdateComment(ctx context.Context, postID, commentID, authorID int64, content string) (*model.Comment, error)
	DeleteComment(ctx context.Context, postID, commentID, authorID int64) error
}

type CommentsHandler struct {
	comments commentService
	log      ports.Logger
}

func NewCommentsHandler(comments commentService, log ports.Logger) *CommentsHandler {
	return &CommentsHandler{
		comments: comments,
		log:      log,
	}
}

func (h *CommentsHandler) CreateComment(ctx context.Context, req *pb.CreateCommentRequest) (*pb.Comment, error) {
	comment, err := h.comments.CreateComment(ctx, req.GetPostId(), req.GetAuthorId(), req.GetContent())
	if err != nil {
		return nil, h.commentError(ctx, "create", req.GetPostId(), err)
	}
	return commentToProto(comment), nil
}

func (h *CommentsHandler) ListComments(ctx context.Context, req *pb.ListCommentsRequest) (*pb.ListCommentsResponse, error) {
	var before *model.CommentCursor
	if cursor := req.GetBefore(); cursor != nil {
		if cursor.GetCreatedAt().CheckValid() != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid comment cursor timestamp")
		}
		before = &model.CommentCursor{
			PostID:    cursor.GetPostId(),
			CommentID: cursor.GetCommentId(),
			CreatedAt: cursor.GetCreatedAt().AsTime(),
		}
	}

	comments, next, err := h.comments.ListComments(ctx, req.GetPostId(), before, int(req.GetLimit()))
	if err != nil {
		return nil, h.commentError(ctx, "list", req.GetPostId(), err)
	}
	result := &pb.ListCommentsResponse{Comments: make([]*pb.Comment, len(comments))}
	for i, comment := range comments {
		result.Comments[i] = commentToProto(comment)
	}
	if next != nil {
		result.NextCursor = &pb.CommentCursor{
			PostId:    next.PostID,
			CommentId: next.CommentID,
			CreatedAt: timestamppb.New(next.CreatedAt),
		}
	}
	return result, nil
}

func (h *CommentsHandler) UpdateComment(ctx context.Context, req *pb.UpdateCommentRequest) (*pb.Comment, error) {
	comment, err := h.comments.UpdateComment(ctx, req.GetPostId(), req.GetCommentId(), req.GetAuthorId(), req.GetContent())
	if err != nil {
		return nil, h.commentError(ctx, "update", req.GetPostId(), err)
	}
	return commentToProto(comment), nil
}

func (h *CommentsHandler) DeleteComment(ctx context.Context, req *pb.DeleteCommentRequest) (*emptypb.Empty, error) {
	if err := h.comments.DeleteComment(ctx, req.GetPostId(), req.GetCommentId(), req.GetAuthorId()); err != nil {
		return nil, h.commentError(ctx, "delete", req.GetPostId(), err)
	}
	return &emptypb.Empty{}, nil
}

func (h *CommentsHandler) commentError(ctx context.Context, operation string, postID int64, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return status.FromContextError(ctxErr).Err()
	}
	switch {
	case errors.Is(err, custom_errors.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, custom_errors.ErrPostNotFound):
		return status.Error(codes.NotFound, "post not found")
	case errors.Is(err, comment_repository.ErrCommentNotFound):
		return status.Error(codes.NotFound, "comment not found")
	case errors.Is(err, custom_errors.ErrForbidden):
		return status.Error(codes.PermissionDenied, "user is not the author")
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, context.Canceled.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, context.DeadlineExceeded.Error())
	default:
		h.log.Error("Comment operation failed", slog.String("operation", operation), slog.Int64("post_id", postID))
		return status.Error(codes.Internal, "comment operation failed")
	}
}

func commentToProto(comment *model.Comment) *pb.Comment {
	return &pb.Comment{
		Id:        comment.ID,
		PostId:    comment.PostID,
		AuthorId:  comment.AuthorID,
		Content:   comment.Content,
		CreatedAt: timestamppb.New(comment.CreatedAt),
		UpdatedAt: timestamppb.New(comment.UpdatedAt),
	}
}
