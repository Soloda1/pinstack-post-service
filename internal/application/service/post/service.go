package post_service

import (
	"context"
	"errors"
	"log/slog"
	model "pinstack-post-service/internal/domain/models"
	output "pinstack-post-service/internal/domain/ports/output"
	media_repository "pinstack-post-service/internal/domain/ports/output/media"
	post_repository "pinstack-post-service/internal/domain/ports/output/post"
	tag_repository "pinstack-post-service/internal/domain/ports/output/tag"
	user_client "pinstack-post-service/internal/domain/ports/output/user"
	"pinstack-post-service/internal/infrastructure/outbound/repository/postgres"
	"strings"

	"github.com/soloda1/pinstack-proto-definitions/custom_errors"
)

type PostService struct {
	postRepo   post_repository.Repository
	tagRepo    tag_repository.Repository
	mediaRepo  media_repository.Repository
	uow        postgres.UnitOfWork
	log        output.Logger
	userClient user_client.Client
	metrics    output.MetricsProvider
}

func NewPostService(
	postRepo post_repository.Repository,
	tagRepo tag_repository.Repository,
	mediaRepo media_repository.Repository,
	uow postgres.UnitOfWork,
	log output.Logger,
	userClient user_client.Client,
	metrics output.MetricsProvider,
) *PostService {
	return &PostService{
		postRepo:   postRepo,
		tagRepo:    tagRepo,
		mediaRepo:  mediaRepo,
		uow:        uow,
		log:        log,
		userClient: userClient,
		metrics:    metrics,
	}
}

func (s *PostService) CreatePost(ctx context.Context, post *model.CreatePostDTO) (result *model.PostDetailed, err error) {
	author, err := s.userClient.GetUser(ctx, post.AuthorID)
	if err != nil {
		s.metrics.IncrementPostOperations("create", false)
		s.log.Error("Failed to get author from user service", slog.String("error", err.Error()))
		return nil, custom_errors.ErrExternalServiceError
	}

	tx, err := s.uow.Begin(ctx)
	if err != nil {
		s.log.Error("Failed to start transaction", slog.String("error", err.Error()))
		return nil, custom_errors.ErrDatabaseQuery
	}

	var txCommitted bool
	defer func() {
		if !txCommitted && tx != nil {
			rollbackErr := tx.Rollback(ctx)
			if rollbackErr != nil {
				if !strings.Contains(rollbackErr.Error(), "tx is closed") && !strings.Contains(rollbackErr.Error(), "commit unexpectedly resulted in rollback") {
					s.log.Error("Failed to rollback transaction", slog.String("error", rollbackErr.Error()))
				} else {
					s.log.Debug("Transaction already closed during rollback", slog.String("error", rollbackErr.Error()))
				}
			}
		}
	}()

	postRepo := tx.PostRepository()
	mediaRepo := tx.MediaRepository()
	tagRepo := tx.TagRepository()

	tagNames := uniqueTagNames(post.Tags)
	createdTags := make([]*model.Tag, 0, len(tagNames))
	createdMedia := make([]*model.PostMedia, 0, len(post.MediaItems))

	newPost := &model.Post{
		AuthorID: post.AuthorID,
		Title:    post.Title,
		Content:  post.Content,
	}
	createdPost, err := postRepo.Create(ctx, newPost)
	if err != nil {
		s.metrics.IncrementPostOperations("create", false)
		if errors.Is(err, custom_errors.ErrDatabaseQuery) {
			s.log.Error("Database error in create post", slog.String("error", err.Error()))
			return nil, custom_errors.ErrDatabaseQuery
		}
		s.log.Error("Failed to create post", slog.String("error", err.Error()))
		return nil, err
	}

	if len(post.MediaItems) > 0 {
		media := make([]*model.PostMedia, 0, len(post.MediaItems))
		for _, m := range post.MediaItems {
			media = append(media, &model.PostMedia{
				PostID:   createdPost.ID,
				URL:      m.URL,
				Type:     m.Type,
				Position: m.Position,
			})
		}
		err = mediaRepo.Attach(ctx, createdPost.ID, media)
		if err != nil {
			s.metrics.IncrementPostOperations("create", false)
			s.log.Error("Failed to attach media to post", slog.String("error", err.Error()))
			return nil, custom_errors.ErrMediaAttachFailed
		}
		createdMedia, err = mediaRepo.GetByPost(ctx, createdPost.ID)
		if err != nil {
			s.metrics.IncrementPostOperations("create", false)
			s.log.Error("Failed to get media by post", slog.String("error", err.Error()))
			return nil, custom_errors.ErrMediaQueryFailed
		}
	}

	if len(tagNames) > 0 {
		existingTags, err := tagRepo.FindByNames(ctx, tagNames)
		if err != nil {
			s.metrics.IncrementPostOperations("create", false)
			s.log.Error("Failed to find existing tags", slog.String("error", err.Error()))
			return nil, custom_errors.ErrTagQueryFailed
		}
		existingTagNames := make(map[string]*model.Tag)
		for _, tag := range existingTags {
			existingTagNames[tag.Name] = tag
			createdTags = append(createdTags, tag)
		}
		missingTags := make([]string, 0)
		for _, name := range tagNames {
			if _, found := existingTagNames[name]; !found {
				missingTags = append(missingTags, name)
			}
		}

		for _, name := range missingTags {
			createdTag, tagErr := tagRepo.Create(ctx, name)
			if tagErr != nil {
				s.metrics.IncrementPostOperations("create", false)
				if errors.Is(tagErr, custom_errors.ErrTagCreateFailed) {
					s.log.Error("Failed to create tag", slog.String("error", tagErr.Error()))
					return nil, custom_errors.ErrTagCreateFailed
				}
				s.log.Error("Unknown error while creating tag", slog.String("error", tagErr.Error()))
				return nil, custom_errors.ErrUnknownTagError
			}
			createdTags = append(createdTags, createdTag)
		}

		tagErr := tagRepo.TagPost(ctx, createdPost.ID, tagNames)
		if tagErr != nil {
			s.metrics.IncrementPostOperations("create", false)
			if errors.Is(tagErr, custom_errors.ErrPostNotFound) {
				s.log.Debug("Post not found when adding tags", slog.String("error", tagErr.Error()))
				return nil, custom_errors.ErrPostNotFound
			}
			if errors.Is(tagErr, custom_errors.ErrTagNotFound) {
				s.log.Debug("Tag not found when adding to post", slog.String("error", tagErr.Error()))
				return nil, custom_errors.ErrTagNotFound
			}
			if errors.Is(tagErr, custom_errors.ErrTagVerifyPostFailed) {
				s.log.Error("Tag verification failed when adding tags to post", slog.String("error", tagErr.Error()))
				return nil, custom_errors.ErrTagVerifyPostFailed
			}
			if errors.Is(tagErr, custom_errors.ErrTagPost) {
				s.log.Error("Failed to add tags to post", slog.String("error", tagErr.Error()))
				return nil, custom_errors.ErrTagPost
			}
			s.log.Error("Unknown error while adding tags to post", slog.String("error", tagErr.Error()))
			return nil, custom_errors.ErrUnknownTagError
		}
	}

	err = tx.Commit(ctx)
	if err != nil {
		s.metrics.IncrementPostOperations("create", false)
		if strings.Contains(err.Error(), "commit unexpectedly resulted in rollback") {
			s.log.Warn("Transaction commit resulted in rollback", slog.String("error", err.Error()))
			return nil, custom_errors.ErrDatabaseQuery
		}
		s.log.Error("Failed to commit transaction", slog.String("error", err.Error()))
		return nil, custom_errors.ErrDatabaseQuery
	}
	txCommitted = true

	postDetailed := &model.PostDetailed{
		Post:   createdPost,
		Author: author,
		Media:  createdMedia,
		Tags:   createdTags,
	}
	s.metrics.IncrementPostOperations("create", true)
	return postDetailed, nil
}

func (s *PostService) GetPostByID(ctx context.Context, id int64) (*model.PostDetailed, error) {
	post, err := s.postRepo.GetByID(ctx, id)
	if err != nil {
		s.metrics.IncrementPostOperations("get", false)
		switch {
		case errors.Is(err, custom_errors.ErrPostNotFound):
			s.log.Debug("Post not found", slog.Int64("id", id))
			return nil, custom_errors.ErrPostNotFound
		default:
			s.log.Error("Failed to get post by id",
				slog.String("error", err.Error()),
				slog.Int64("id", id))
			return nil, custom_errors.ErrDatabaseQuery
		}
	}

	author, err := s.userClient.GetUser(ctx, post.AuthorID)
	if errors.Is(err, custom_errors.ErrUserNotFound) {
		s.log.Debug("Author not found", slog.Int64("authorID", post.AuthorID))
		author = nil
	} else if err != nil {
		s.metrics.IncrementPostOperations("get", false)
		s.log.Error("Failed to get author",
			slog.String("error", err.Error()),
			slog.Int64("authorID", post.AuthorID))
		return nil, custom_errors.ErrExternalServiceError
	}

	var media []*model.PostMedia
	mediaResult, err := s.mediaRepo.GetByPost(ctx, id)
	if err != nil {
		if errors.Is(err, custom_errors.ErrMediaNotFound) {
			s.log.Debug("Media not found for post", slog.Int64("id", id))
			media = []*model.PostMedia{}
		} else {
			s.log.Error("Failed to get media by post",
				slog.String("error", err.Error()),
				slog.Int64("id", id))
			return nil, custom_errors.ErrMediaQueryFailed
		}
	} else {
		media = mediaResult
	}

	var tags []*model.Tag
	tagsResult, err := s.tagRepo.FindByPost(ctx, id)
	if err != nil {
		if errors.Is(err, custom_errors.ErrTagsNotFound) {
			s.log.Debug("Tags not found for post", slog.Int64("id", id))
			tags = []*model.Tag{}
		} else {
			s.log.Error("Failed to find tags by post",
				slog.String("error", err.Error()),
				slog.Int64("id", id))
			return nil, custom_errors.ErrTagQueryFailed
		}
	} else {
		tags = tagsResult
	}

	postDetailed := &model.PostDetailed{
		Post:   post,
		Author: author,
		Media:  media,
		Tags:   tags,
	}
	s.metrics.IncrementPostOperations("get", true)
	return postDetailed, nil
}

func (s *PostService) ListPosts(ctx context.Context, filters *model.PostFilters) ([]*model.PostDetailed, int, error) {
	posts, total, err := s.postRepo.List(ctx, *filters)
	if err != nil {
		s.metrics.IncrementPostOperations("list", false)
		s.log.Error("Failed to list posts", slog.String("error", err.Error()))
		return nil, 0, custom_errors.ErrDatabaseQuery
	}

	result, err := s.listPostDetails(ctx, posts)
	s.metrics.IncrementPostOperations("list", err == nil)
	if err != nil {
		return nil, 0, err
	}
	return result, total, nil
}

func (s *PostService) ListPostsByAuthors(ctx context.Context, authorIDs []int64, before *model.PostCursor, limit int) (posts []*model.PostDetailed, next *model.PostCursor, err error) {
	defer func() {
		s.metrics.IncrementPostOperations("list_by_authors", err == nil)
	}()

	if len(authorIDs) == 0 {
		return []*model.PostDetailed{}, nil, nil
	}
	page, err := s.postRepo.ListByAuthors(ctx, authorIDs, before, limit+1)
	if err != nil {
		return nil, nil, custom_errors.ErrDatabaseQuery
	}

	if len(page) > limit {
		page = page[:limit]
		last := page[len(page)-1]
		next = &model.PostCursor{CreatedAt: last.CreatedAt.Time, PostID: last.ID}
	}
	posts, err = s.listPostDetails(ctx, page)
	if err != nil {
		return nil, nil, err
	}
	return posts, next, nil
}

func (s *PostService) listPostDetails(ctx context.Context, posts []*model.Post) ([]*model.PostDetailed, error) {
	result := make([]*model.PostDetailed, 0, len(posts))
	authors := make(map[int64]*model.User)
	for _, post := range posts {
		media, err := s.mediaRepo.GetByPost(ctx, post.ID)
		if err != nil {
			switch {
			case errors.Is(err, custom_errors.ErrMediaNotFound):
				s.log.Debug("Media not found for post", slog.Int64("id", post.ID))
				media = nil
			default:
				s.log.Error("Failed to get media by post", slog.String("error", err.Error()), slog.Int64("id", post.ID))
				return nil, custom_errors.ErrDatabaseQuery
			}
		}

		tags, err := s.tagRepo.FindByPost(ctx, post.ID)
		if err != nil {
			switch {
			case errors.Is(err, custom_errors.ErrTagsNotFound):
				s.log.Debug("Tags not found for post", slog.Int64("id", post.ID))
				tags = nil
			default:
				s.log.Error("Failed to find tags by post", slog.String("error", err.Error()), slog.Int64("id", post.ID))
				return nil, custom_errors.ErrDatabaseQuery
			}
		}

		author, found := authors[post.AuthorID]
		if !found {
			author, err = s.userClient.GetUser(ctx, post.AuthorID)
			switch {
			case errors.Is(err, custom_errors.ErrUserNotFound):
				s.log.Debug("Author not found", slog.Int64("authorID", post.AuthorID))
				author = nil
			case err != nil:
				s.log.Error("Failed to get author", slog.String("error", err.Error()), slog.Int64("authorID", post.AuthorID))
				return nil, custom_errors.ErrDatabaseQuery
			}
			authors[post.AuthorID] = author
		}

		postDetailed := &model.PostDetailed{
			Post:   post,
			Author: author,
			Media:  media,
			Tags:   tags,
		}
		result = append(result, postDetailed)
	}
	return result, nil
}

func (s *PostService) UpdatePost(ctx context.Context, userID int64, id int64, post *model.UpdatePostDTO) (err error) {
	tx, err := s.uow.Begin(ctx)
	if err != nil {
		s.metrics.IncrementPostOperations("update", false)
		s.log.Error("Failed to start transaction", slog.String("error", err.Error()))
		return custom_errors.ErrDatabaseQuery
	}

	var txCommitted bool
	defer func() {
		if !txCommitted && tx != nil {
			rollbackErr := tx.Rollback(ctx)
			if rollbackErr != nil {
				if !strings.Contains(rollbackErr.Error(), "tx is closed") && !strings.Contains(rollbackErr.Error(), "commit unexpectedly resulted in rollback") {
					s.log.Error("Failed to rollback transaction", slog.String("error", rollbackErr.Error()))
				} else {
					s.log.Debug("Transaction already closed during rollback", slog.String("error", rollbackErr.Error()))
				}
			}
		}
	}()

	postRepo := tx.PostRepository()
	mediaRepo := tx.MediaRepository()
	tagRepo := tx.TagRepository()

	existingPost, err := postRepo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, custom_errors.ErrPostNotFound) {
			s.metrics.IncrementPostOperations("update", false)
			s.log.Debug("Post not found for update", slog.Int64("id", id))
			return custom_errors.ErrPostNotFound
		}
		s.metrics.IncrementPostOperations("update", false)
		s.log.Error("Failed to get post for update", slog.String("error", err.Error()), slog.Int64("id", id))
		return custom_errors.ErrDatabaseQuery
	}
	if existingPost.AuthorID != userID {
		s.metrics.IncrementPostOperations("update", false)
		s.log.Debug("User is not author of post", slog.Int64("userID", userID), slog.Int64("authorID", existingPost.AuthorID))
		return custom_errors.ErrInvalidInput
	}

	_, err = postRepo.Update(ctx, id, post)
	if err != nil {
		if errors.Is(err, custom_errors.ErrPostNotFound) {
			s.metrics.IncrementPostOperations("update", false)
			s.log.Debug("Post not found for update", slog.Int64("id", id))
			return custom_errors.ErrPostNotFound
		}
		s.metrics.IncrementPostOperations("update", false)
		s.log.Error("Failed to update post", slog.String("error", err.Error()), slog.Int64("id", id))
		return custom_errors.ErrDatabaseQuery
	}

	if len(post.MediaItems) > 0 {
		media, err := mediaRepo.GetByPost(ctx, id)
		if err != nil {
			if errors.Is(err, custom_errors.ErrMediaNotFound) {
				s.metrics.IncrementPostOperations("update", false)
				s.log.Debug("Media not found for update", slog.Int64("id", id))
				return custom_errors.ErrMediaNotFound
			}
			s.metrics.IncrementPostOperations("update", false)
			s.log.Error("Failed to get post media", slog.String("error", err.Error()), slog.Int64("id", id))
			return custom_errors.ErrDatabaseQuery
		}
		mediaIds := make([]int64, 0, len(media))
		for _, mediaItem := range media {
			mediaIds = append(mediaIds, mediaItem.ID)
		}
		err = mediaRepo.Detach(ctx, mediaIds)
		if err != nil {
			s.metrics.IncrementPostOperations("update", false)
			s.log.Error("Failed to clear media for post", slog.String("error", err.Error()), slog.Int64("id", id))
			return custom_errors.ErrMediaAttachFailed
		}
		if len(post.MediaItems) > 0 {
			media := make([]*model.PostMedia, 0, len(post.MediaItems))
			for _, m := range post.MediaItems {
				media = append(media, &model.PostMedia{
					PostID:   id,
					URL:      m.URL,
					Type:     m.Type,
					Position: m.Position,
				})
			}
			err = mediaRepo.Attach(ctx, id, media)
			if err != nil {
				s.metrics.IncrementPostOperations("update", false)
				s.log.Error("Failed to attach media to post", slog.String("error", err.Error()), slog.Int64("id", id))
				return custom_errors.ErrMediaAttachFailed
			}
		}
	}

	if tagNames := uniqueTagNames(post.Tags); len(tagNames) > 0 {
		for _, name := range tagNames {
			_, tagErr := tagRepo.Create(ctx, name)
			if tagErr != nil && !errors.Is(tagErr, custom_errors.ErrTagAlreadyExists) {
				if errors.Is(tagErr, custom_errors.ErrTagCreateFailed) {
					s.metrics.IncrementPostOperations("update", false)
					s.log.Error("Failed to create tag", slog.String("error", tagErr.Error()))
					return custom_errors.ErrTagCreateFailed
				}
				s.metrics.IncrementPostOperations("update", false)
				s.log.Error("Unknown error creating tag", slog.String("error", tagErr.Error()))
				return custom_errors.ErrUnknownTagError
			}
		}
		err = tagRepo.ReplacePostTags(ctx, id, tagNames)
		if err != nil {
			if errors.Is(err, custom_errors.ErrPostNotFound) {
				s.metrics.IncrementPostOperations("update", false)
				s.log.Debug("Post not found when tagging", slog.String("error", err.Error()))
				return custom_errors.ErrPostNotFound
			}
			if errors.Is(err, custom_errors.ErrTagNotFound) {
				s.metrics.IncrementPostOperations("update", false)
				s.log.Debug("Tag not found when tagging post", slog.String("error", err.Error()))
				return custom_errors.ErrTagNotFound
			}
			if errors.Is(err, custom_errors.ErrTagVerifyPostFailed) {
				s.metrics.IncrementPostOperations("update", false)
				s.log.Error("Tag verify post failed", slog.String("error", err.Error()))
				return custom_errors.ErrTagVerifyPostFailed
			}
			if errors.Is(err, custom_errors.ErrTagPost) {
				s.metrics.IncrementPostOperations("update", false)
				s.log.Error("Failed to tag post", slog.String("error", err.Error()))
				return custom_errors.ErrTagPost
			}
			s.metrics.IncrementPostOperations("update", false)
			s.log.Error("Unknown error tagging post", slog.String("error", err.Error()))
			return err
		}
	}

	err = tx.Commit(ctx)
	if err != nil {
		if strings.Contains(err.Error(), "commit unexpectedly resulted in rollback") {
			s.metrics.IncrementPostOperations("update", false)
			s.log.Warn("Transaction commit resulted in rollback", slog.String("error", err.Error()))
			return custom_errors.ErrDatabaseQuery
		}
		s.metrics.IncrementPostOperations("update", false)
		s.log.Error("Failed to commit transaction", slog.String("error", err.Error()))
		return custom_errors.ErrDatabaseQuery
	}
	txCommitted = true

	s.metrics.IncrementPostOperations("update", true)
	return nil
}

func (s *PostService) DeletePost(ctx context.Context, userID int64, id int64) (err error) {
	tx, err := s.uow.Begin(ctx)
	if err != nil {
		s.metrics.IncrementPostOperations("delete", false)
		s.log.Error("Failed to start transaction", slog.String("error", err.Error()))
		return custom_errors.ErrDatabaseQuery
	}

	var txCommitted bool
	defer func() {
		if !txCommitted && tx != nil {
			rollbackErr := tx.Rollback(ctx)
			if rollbackErr != nil {
				if !strings.Contains(rollbackErr.Error(), "tx is closed") && !strings.Contains(rollbackErr.Error(), "commit unexpectedly resulted in rollback") {
					s.log.Error("Failed to rollback transaction", slog.String("error", rollbackErr.Error()))
				} else {
					s.log.Debug("Transaction already closed during rollback", slog.String("error", rollbackErr.Error()))
				}
			}
		}
	}()

	postRepo := tx.PostRepository()
	mediaRepo := tx.MediaRepository()
	tagRepo := tx.TagRepository()

	post, err := postRepo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, custom_errors.ErrPostNotFound) {
			s.metrics.IncrementPostOperations("delete", false)
			s.log.Debug("Post not found when deleting post", slog.String("error", err.Error()))
			return custom_errors.ErrPostNotFound
		} else {
			s.metrics.IncrementPostOperations("delete", false)
			s.log.Error("Failed to get post", slog.String("error", err.Error()), slog.Int64("id", id))
			return custom_errors.ErrDatabaseQuery
		}
	}
	if post.AuthorID != userID {
		s.metrics.IncrementPostOperations("delete", false)
		s.log.Debug("User is not author of post", slog.Int64("userID", userID), slog.Int64("authorID", post.AuthorID))
		return custom_errors.ErrForbidden
	}

	media, err := mediaRepo.GetByPost(ctx, id)
	if err != nil {
		if errors.Is(err, custom_errors.ErrMediaNotFound) {
			s.log.Debug("Media not found for post during delete", slog.Int64("id", id))
			media = nil
		} else {
			s.metrics.IncrementPostOperations("delete", false)
			s.log.Error("Failed to get media for post during delete", slog.String("error", err.Error()), slog.Int64("id", id))
			return custom_errors.ErrMediaQueryFailed
		}
	}
	mediaIds := make([]int64, 0, len(media))
	for _, mediaItem := range media {
		mediaIds = append(mediaIds, mediaItem.ID)
	}
	if len(mediaIds) > 0 {
		err = mediaRepo.Detach(ctx, mediaIds)
		if err != nil {
			if errors.Is(err, custom_errors.ErrMediaNotFound) {
				s.log.Debug("Media not found for post during detach", slog.Int64("id", id))
			} else {
				s.metrics.IncrementPostOperations("delete", false)
				s.log.Error("Failed to detach media for post", slog.String("error", err.Error()), slog.Int64("id", id))
				return custom_errors.ErrMediaDetachFailed
			}
		}
	}

	tags, err := tagRepo.FindByPost(ctx, id)
	if err != nil {
		if errors.Is(err, custom_errors.ErrTagsNotFound) {
			s.log.Debug("Tags not found for post during delete", slog.Int64("id", id))
			tags = nil
		} else {
			s.metrics.IncrementPostOperations("delete", false)
			s.log.Error("Failed to get tags for post during delete", slog.String("error", err.Error()), slog.Int64("id", id))
			return custom_errors.ErrTagQueryFailed
		}
	}
	tagNames := make([]string, 0, len(tags))
	for _, tag := range tags {
		tagNames = append(tagNames, tag.Name)
	}
	if len(tagNames) > 0 {
		err = tagRepo.UntagPost(ctx, id, tagNames)
		if err != nil {
			if errors.Is(err, custom_errors.ErrTagNotFound) {
				s.log.Debug("Tags not found for post during untag", slog.Int64("id", id))
			} else {
				s.metrics.IncrementPostOperations("delete", false)
				s.log.Error("Failed to untag post", slog.String("error", err.Error()), slog.Int64("id", id))
				return custom_errors.ErrTagDeleteFailed
			}
		}
	}
	err = postRepo.Delete(ctx, id)
	if err != nil {
		if errors.Is(err, custom_errors.ErrPostNotFound) {
			s.metrics.IncrementPostOperations("delete", false)
			s.log.Debug("Post not found for delete", slog.Int64("id", id))
			return custom_errors.ErrPostNotFound
		}
		s.metrics.IncrementPostOperations("delete", false)
		s.log.Error("Failed to delete post", slog.String("error", err.Error()), slog.Int64("id", id))
		return custom_errors.ErrDatabaseQuery
	}
	err = tx.Commit(ctx)
	if err != nil {
		if strings.Contains(err.Error(), "commit unexpectedly resulted in rollback") {
			s.metrics.IncrementPostOperations("delete", false)
			s.log.Warn("Transaction commit resulted in rollback", slog.String("error", err.Error()))
			return custom_errors.ErrDatabaseQuery
		}
		s.metrics.IncrementPostOperations("delete", false)
		s.log.Error("Failed to commit transaction", slog.String("error", err.Error()))
		return custom_errors.ErrDatabaseQuery
	}
	txCommitted = true
	s.metrics.IncrementPostOperations("delete", true)
	return nil
}

func uniqueTagNames(names []string) []string {
	if len(names) < 2 {
		return names
	}

	seen := make(map[string]struct{}, len(names))
	unique := make([]string, 0, len(names))
	for _, name := range names {
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		unique = append(unique, name)
	}
	return unique
}
