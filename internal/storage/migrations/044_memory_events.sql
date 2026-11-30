CREATE TABLE memory_events (
    id          {{ID}},
    agent_id    TEXT    NOT NULL,
    bot_id      BIGINT  NOT NULL,
    chat_id     BIGINT  NOT NULL,
    kind        TEXT    NOT NULL CHECK (kind IN ('event','directive','note')),
    event_date  TEXT    NOT NULL DEFAULT '',
    granularity TEXT    NOT NULL DEFAULT 'event' CHECK (granularity IN ('event','day','week')),
    content     TEXT    NOT NULL,
    through_id  BIGINT  NOT NULL DEFAULT 0,
    seq         INTEGER NOT NULL DEFAULT 0,
    created_at  BIGINT  NOT NULL,
    FOREIGN KEY (agent_id, bot_id, chat_id)
        REFERENCES chat_directory (agent_id, bot_id, chat_id)
);
CREATE UNIQUE INDEX memory_events_source ON memory_events (agent_id, bot_id, chat_id, through_id, seq);
CREATE INDEX memory_events_timeline ON memory_events (agent_id, bot_id, chat_id, kind, event_date)
