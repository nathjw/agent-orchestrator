-- +goose Up
CREATE TABLE artifact_operations (
 session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 request_id TEXT NOT NULL,
 input_json TEXT NOT NULL CHECK(json_valid(input_json)),
 turn_id TEXT REFERENCES conversation_turns(id) ON DELETE SET NULL,
 result_json TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(session_id, request_id)
);

-- +goose Down
DROP TABLE artifact_operations;
