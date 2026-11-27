-- +goose Up
CREATE TABLE review_chat_retirements (
    review_id TEXT PRIMARY KEY REFERENCES review(id) ON DELETE CASCADE,
    controller_generation TEXT NOT NULL CHECK (controller_generation != ''),
    host_identity TEXT NOT NULL CHECK (host_identity != ''),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    retry_at TIMESTAMP NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'confirmed', 'failed')),
    last_error TEXT NOT NULL DEFAULT ''
);

-- +goose StatementBegin
CREATE TRIGGER review_retirement_generation_changed
AFTER UPDATE OF controller_generation, interface_mode, is_archived ON review
WHEN OLD.controller_generation != NEW.controller_generation OR NEW.interface_mode != 'chat' OR NEW.is_archived = TRUE
BEGIN
    DELETE FROM review_chat_retirements WHERE review_id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER review_retirement_new_turn
AFTER INSERT ON conversation_turns
WHEN NEW.handled_by_review_id IS NOT NULL AND NEW.state NOT IN ('completed', 'recovered', 'failed', 'interrupted', 'cancelled')
BEGIN
    DELETE FROM review_chat_retirements WHERE review_id = NEW.handled_by_review_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER review_retirement_turn_became_active
AFTER UPDATE OF state, handled_by_review_id ON conversation_turns
WHEN NEW.handled_by_review_id IS NOT NULL AND NEW.state NOT IN ('completed', 'recovered', 'failed', 'interrupted', 'cancelled')
BEGIN
    DELETE FROM review_chat_retirements WHERE review_id = NEW.handled_by_review_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER review_retirement_new_pass
AFTER INSERT ON review_run WHEN NEW.status = 'running'
BEGIN
    DELETE FROM review_chat_retirements WHERE review_id = NEW.review_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER review_retirement_pass_became_active
AFTER UPDATE OF status ON review_run WHEN NEW.status = 'running'
BEGIN
    DELETE FROM review_chat_retirements WHERE review_id = NEW.review_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER review_retirement_pass_became_active;
DROP TRIGGER review_retirement_new_pass;
DROP TRIGGER review_retirement_turn_became_active;
DROP TRIGGER review_retirement_new_turn;
DROP TRIGGER review_retirement_generation_changed;
DROP TABLE review_chat_retirements;
