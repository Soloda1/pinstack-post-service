package post_grpc

import (
	"context"
	"log/slog"

	model "pinstack-post-service/internal/domain/models"
	ports "pinstack-post-service/internal/domain/ports/output"

	"github.com/go-playground/validator/v10"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type PostsByAuthorsLister interface {
	ListPostsByAuthors(ctx context.Context, authorIDs []int64, before *model.PostCursor, limit int) ([]*model.PostDetailed, *model.PostCursor, error)
}

type ListPostsByAuthorsHandler struct {
	postService PostsByAuthorsLister
	validate    *validator.Validate
	log         ports.Logger
}

func NewListPostsByAuthorsHandler(postService PostsByAuthorsLister, validate *validator.Validate, log ports.Logger) *ListPostsByAuthorsHandler {
	return &ListPostsByAuthorsHandler{postService: postService, validate: validate, log: log}
}

type listPostsByAuthorsRequest struct {
	AuthorIDs []int64 `validate:"dive,gt=0"`
	Limit     int     `validate:"gte=1,lte=100"`
}

func (h *ListPostsByAuthorsHandler) ListPostsByAuthors(ctx context.Context, req *pb.ListPostsByAuthorsRequest) (*pb.ListPostsByAuthorsResponse, error) {
	input := listPostsByAuthorsRequest{AuthorIDs: req.GetAuthorIds(), Limit: int(req.GetLimit())}
	if err := h.validate.Struct(input); err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	var before *model.PostCursor
	if cursor := req.GetBefore(); cursor != nil {
		if cursor.GetPostId() <= 0 || cursor.GetCreatedAt().CheckValid() != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid post cursor")
		}
		before = &model.PostCursor{CreatedAt: cursor.GetCreatedAt().AsTime(), PostID: cursor.GetPostId()}
	}

	posts, next, err := h.postService.ListPostsByAuthors(ctx, input.AuthorIDs, before, input.Limit)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, status.FromContextError(ctxErr).Err()
		}
		h.log.Error("Failed to list posts by authors", slog.Any("error", err))
		return nil, status.Error(codes.Internal, "failed to list posts")
	}

	resp := &pb.ListPostsByAuthorsResponse{Posts: make([]*pb.FeedPost, len(posts))}
	for i, post := range posts {
		item := &pb.FeedPost{Post: listPostToProto(post)}
		if author := post.Author; author != nil {
			item.Author = &pb.PostAuthor{Username: author.Username, FullName: author.FullName, AvatarUrl: author.AvatarURL}
		}
		resp.Posts[i] = item
	}
	if next != nil {
		resp.NextCursor = &pb.PostCursor{CreatedAt: timestamppb.New(next.CreatedAt), PostId: next.PostID}
	}
	return resp, nil
}
