-- Behaviour reviews are triggered by messages absorbed into memory since the
-- last review, counted across background and session compaction.
ALTER TABLE chat_directory ADD COLUMN review_pending_messages BIGINT NOT NULL DEFAULT 0;
-- Chats that already compacted are owed a review: reviews stopped being
-- queued once session compaction absorbed every message.
UPDATE chat_directory SET review_pending_messages = 1000000 WHERE compaction_count > 0;
