package post_grpc

import (
	"context"
	post_service "pinstack-post-service/internal/domain/ports/input/post"
	ports "pinstack-post-service/internal/domain/ports/output"

	"github.com/go-playground/validator/v10"
	pb "github.com/soloda1/pinstack-proto-definitions/gen/go/pinstack-proto-definitions/post/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
)

const MaxMediaPosition = 9
const MinMediaPosition = 1

var validate = validator.New()

type PostGRPCService struct {
	pb.UnimplementedPostServiceServer
	postService               post_service.Service
	log                       ports.Logger
	comments                  commentService
	likes                     likeService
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
		postService:               postService,
		log:                       log,
		comments:                  comments,
		likes:                     likes,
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
	post, err := s.getPostHandler.GetPost(ctx, req)
	if err != nil {
		return nil, err
	}
	// Read the count after the content cache, so like changes are visible on cache hits.
	summary, err := s.likes.Get(ctx, post.GetId(), 0)
	if err != nil {
		return nil, s.likeError(ctx, "get_post_count", err)
	}
	post.LikesCount = proto.Int64(summary.Count)
	return post, nil
}

func (s *PostGRPCService) ListPosts(ctx context.Context, req *pb.ListPostsRequest) (*pb.ListPostsResponse, error) {
	response, err := s.listPostsHandler.ListPosts(ctx, req)
	if err != nil || len(response.GetPosts()) == 0 {
		return response, err
	}
	ids := make([]int64, len(response.Posts))
	for i, post := range response.Posts {
		ids[i] = post.GetId()
	}
	summaries, err := s.likes.Summaries(ctx, ids, 0)
	if err != nil {
		return nil, s.likeError(ctx, "list_post_counts", err)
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

func (s *PostGRPCService) ListPostsByAuthors(ctx context.Context, req *pb.ListPostsByAuthorsRequest) (*pb.ListPostsByAuthorsResponse, error) {
	viewerID := req.GetViewerId()
	if req != nil && req.ViewerId != nil && viewerID <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid viewer ID")
	}
	response, err := s.listPostsByAuthorsHandler.ListPostsByAuthors(ctx, req)
	if err != nil || len(response.GetPosts()) == 0 {
		return response, err
	}
	ids := make([]int64, len(response.Posts))
	for i, item := range response.Posts {
		ids[i] = item.GetPost().GetId()
	}
	summaries, err := s.likes.Summaries(ctx, ids, viewerID)
	if err != nil {
		return nil, s.likeError(ctx, "list_feed_likes", err)
	}
	// A post can disappear between the page and summary reads. Keep the original cursor position.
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

func (s *PostGRPCService) UpdatePost(ctx context.Context, req *pb.UpdatePostRequest) (*pb.Post, error) {
	return s.updatePostHandler.UpdatePost(ctx, req)
}

func (s *PostGRPCService) DeletePost(ctx context.Context, req *pb.DeletePostRequest) (*emptypb.Empty, error) {
	return s.deletePostHandler.DeletePost(ctx, req)
}
