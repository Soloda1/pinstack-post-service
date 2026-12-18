CREATE TABLE post_comments (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    post_id    bigint      NOT NULL CONSTRAINT post_comments_post_id_fkey REFERENCES posts(id) ON DELETE CASCADE,
    author_id  bigint      NOT NULL,
    content    text        NOT NULL CHECK (char_length(content) BETWEEN 1 AND 2000),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_post_comments_post_id_created_at_id
    ON post_comments (post_id, created_at DESC, id DESC);
