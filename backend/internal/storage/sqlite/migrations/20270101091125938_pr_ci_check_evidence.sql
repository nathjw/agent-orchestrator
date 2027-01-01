-- +goose Up
-- The acknowledgement hash can lag this observation. Historical check
-- rows do not prove a complete provider listing, so leave them unbound.
ALTER TABLE pr ADD COLUMN ci_check_evidence TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE pr DROP COLUMN ci_check_evidence;
