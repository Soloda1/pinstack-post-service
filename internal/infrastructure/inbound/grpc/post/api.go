package post_grpc

import (
	"context"
	post_service "pinstack-post-service/internal/domain/ports/input/post"
	ports "pinstack-post-service/internal/domain/ports/output"

	"github.com/go-playground/validator/v10"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

const MaxMediaPosition = 9
const MinMediaPosition = 1

var validate = validator.New()

type PostGRPCService struct {
	pb.UnimplementedPostServiceServer
	commentsHandler           *CommentsHandler
	likesHandler              *LikesHandler
	createPostHandler         *CreatePostHandler
	getPostHandler            *GetPostHandler
	listPostsHandler          *ListPostsHandler
	listPostsByAuthorsHandler *ListPostsByAuthorsHandler
	updatePostHandler         *UpdatePostHandler
	deletePostHandler         *DeletePostHandler
}

func NewPostGRPCService(postService post_service.Service, comments commentService, likes likeService, log ports.Logger) *PostGRPCService {
	createPostHandler := NewCreatePostHandler(postService, validate, log)
	getPostHandler := NewGetPostHandler(postService, validate, log)
	listPostsHandler := NewListPostsHandler(postService, validate, log)
	updatePostHandler := NewUpdatePostHandler(postService, validate, log)
	deletePostHandler := NewDeletePostHandler(postService, validate, log)
	return &PostGRPCService{
		commentsHandler:           NewCommentsHandler(comments, log),
		likesHandler:              NewLikesHandler(likes, log),
		createPostHandler:         createPostHandler,
		getPostHandler:            getPostHandler,
		listPostsHandler:          listPostsHandler,
		listPostsByAuthorsHandler: NewListPostsByAuthorsHandler(postService, validate, log),
		updatePostHandler:         updatePostHandler,
		deletePostHandler:         deletePostHandler,
	}
}

func (s *PostGRPCService) CreateComment(ctx context.Context, req *pb.CreateCommentRequest) (*pb.Comment, error) {
	return s.commentsHandler.CreateComment(ctx, req)
}

func (s *PostGRPCService) ListComments(ctx context.Context, req *pb.ListCommentsRequest) (*pb.ListCommentsResponse, error) {
	return s.commentsHandler.ListComments(ctx, req)
}

func (s *PostGRPCService) UpdateComment(ctx context.Context, req *pb.UpdateCommentRequest) (*pb.Comment, error) {
	return s.commentsHandler.UpdateComment(ctx, req)
}

func (s *PostGRPCService) DeleteComment(ctx context.Context, req *pb.DeleteCommentRequest) (*emptypb.Empty, error) {
	return s.commentsHandler.DeleteComment(ctx, req)
}

func (s *PostGRPCService) SetPostLike(ctx context.Context, req *pb.PostLikeRequest) (*emptypb.Empty, error) {
	return s.likesHandler.SetPostLike(ctx, req)
}

func (s *PostGRPCService) RemovePostLike(ctx context.Context, req *pb.PostLikeRequest) (*emptypb.Empty, error) {
	return s.likesHandler.RemovePostLike(ctx, req)
}

func (s *PostGRPCService) GetPostLike(ctx context.Context, req *pb.PostLikeRequest) (*pb.PostLikeSummary, error) {
	return s.likesHandler.GetPostLike(ctx, req)
}

func (s *PostGRPCService) CreatePost(ctx context.Context, req *pb.CreatePostRequest) (*pb.Post, error) {
	return s.createPostHandler.CreatePost(ctx, req)
}

func (s *PostGRPCService) GetPost(ctx context.Context, req *pb.GetPostRequest) (*pb.Post, error) {
	post, err := s.getPostHandler.GetPost(ctx, req)
	if err != nil {
		return nil, err
	}
	return s.likesHandler.addLikeCount(ctx, post)
}

func (s *PostGRPCService) ListPosts(ctx context.Context, req *pb.ListPostsRequest) (*pb.ListPostsResponse, error) {
	response, err := s.listPostsHandler.ListPosts(ctx, req)
	if err != nil || len(response.GetPosts()) == 0 {
		return response, err
	}
	return s.likesHandler.addPublicLikeCounts(ctx, response)
}

func (s *PostGRPCService) ListPostsByAuthors(ctx context.Context, req *pb.ListPostsByAuthorsRequest) (*pb.ListPostsByAuthorsResponse, error) {
	viewerID := req.GetViewerId()
	if req != nil && req.ViewerId != nil && viewerID <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid viewer ID")
	}
	response, err := s.listPostsByAuthorsHandler.ListPostsByAuthors(ctx, req)
	if err != nil || len(response.GetPosts()) == 0 {
		return response, err
	}
	return s.likesHandler.addFeedLikes(ctx, response, viewerID)
}

func (s *PostGRPCService) UpdatePost(ctx context.Context, req *pb.UpdatePostRequest) (*pb.Post, error) {
	return s.updatePostHandler.UpdatePost(ctx, req)
}

func (s *PostGRPCService) DeletePost(ctx context.Context, req *pb.DeletePostRequest) (*emptypb.Empty, error) {
	return s.deletePostHandler.DeletePost(ctx, req)
}
