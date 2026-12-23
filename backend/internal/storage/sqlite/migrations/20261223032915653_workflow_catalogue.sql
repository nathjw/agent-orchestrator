-- +goose Up
CREATE TABLE workflow_catalogue (
 project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 ref TEXT NOT NULL,
 revision INTEGER NOT NULL CHECK(revision>0),
 published BOOLEAN NOT NULL,
 source TEXT NOT NULL,
 presets TEXT NOT NULL,
 PRIMARY KEY(project_id,ref)
);
-- +goose StatementBegin
CREATE TRIGGER immutable_workflow_revision BEFORE UPDATE ON workflow_catalogue WHEN OLD.published=1 BEGIN
 SELECT RAISE(ABORT,'published workflow is immutable');
END;
-- +goose StatementEnd
-- +goose Down
DROP TABLE workflow_catalogue;
