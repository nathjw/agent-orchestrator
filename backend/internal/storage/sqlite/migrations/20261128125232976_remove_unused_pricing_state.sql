-- +goose Up
DROP TABLE usage_price_overrides;
DROP TABLE usage_tier_repairs;

-- +goose Down
-- Removed private-fork pricing state is intentionally not reconstructed.
