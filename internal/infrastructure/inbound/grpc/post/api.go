package post_grpc

import (
	"context"
	"google.golang.org/protobuf/types/known/emptypb"
	post_service "pinstack-post-service/internal/domain/ports/input/post"
	ports "pinstack-post-service/internal/domain/ports/output"

	"github.com/go-playground/validator/v10"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
)

const MaxMediaPosition = 9
const MinMediaPosition = 1

var validate = validator.New()

type PostGRPCService struct {
	pb.UnimplementedPostServiceServer
	postService               post_service.Service
	log                       ports.Logger
	comments                  commentService
	createPostHandler         *CreatePostHandler
	getPostHandler            *GetPostHandler
	listPostsHandler          *ListPostsHandler
	listPostsByAuthorsHandler *ListPostsByAuthorsHandler
	updatePostHandler         *UpdatePostHandler
	deletePostHandler         *DeletePostHandler
}

func NewPostGRPCService(postService post_service.Service, comments commentService, log ports.Logger) *PostGRPCService {
	createPostHandler := NewCreatePostHandler(postService, validate, log)
	getPostHandler := NewGetPostHandler(postService, validate, log)
	listPostsHandler := NewListPostsHandler(postService, validate, log)
	updatePostHandler := NewUpdatePostHandler(postService, validate, log)
	deletePostHandler := NewDeletePostHandler(postService, validate, log)
	return &PostGRPCService{
		postService:               postService,
		log:                       log,
		comments:                  comments,
		createPostHandler:         createPostHandler,
		getPostHandler:            getPostHandler,
		listPostsHandler:          listPostsHandler,
		listPostsByAuthorsHandler: NewListPostsByAuthorsHandler(postService, validate, log),
		updatePostHandler:         updatePostHandler,
		deletePostHandler:         deletePostHandler,
	}
}

func (s *PostGRPCService) CreatePost(ctx context.Context, req *pb.CreatePostRequest) (*pb.Post, error) {
	return s.createPostHandler.CreatePost(ctx, req)
}

func (s *PostGRPCService) GetPost(ctx context.Context, req *pb.GetPostRequest) (*pb.Post, error) {
	return s.getPostHandler.GetPost(ctx, req)
}

func (s *PostGRPCService) ListPosts(ctx context.Context, req *pb.ListPostsRequest) (*pb.ListPostsResponse, error) {
	return s.listPostsHandler.ListPosts(ctx, req)
}

func (s *PostGRPCService) ListPostsByAuthors(ctx context.Context, req *pb.ListPostsByAuthorsRequest) (*pb.ListPostsByAuthorsResponse, error) {
	return s.listPostsByAuthorsHandler.ListPostsByAuthors(ctx, req)
}

func (s *PostGRPCService) UpdatePost(ctx context.Context, req *pb.UpdatePostRequest) (*pb.Post, error) {
	return s.updatePostHandler.UpdatePost(ctx, req)
}

func (s *PostGRPCService) DeletePost(ctx context.Context, req *pb.DeletePostRequest) (*emptypb.Empty, error) {
	return s.deletePostHandler.DeletePost(ctx, req)
}
