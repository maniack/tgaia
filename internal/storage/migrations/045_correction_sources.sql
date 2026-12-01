ALTER TABLE behavior_corrections ADD COLUMN source_message_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE behavior_corrections ADD COLUMN source_thread_id BIGINT NOT NULL DEFAULT 0;
