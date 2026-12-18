CREATE TABLE post_likes (
    post_id bigint NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    user_id bigint NOT NULL CHECK (user_id > 0),
    PRIMARY KEY (post_id, user_id)
);
