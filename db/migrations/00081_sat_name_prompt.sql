-- +goose Up
-- Claude's answers about names keep the edition of the instructions they
-- were given (spec 37.3): the answers to an older edition are asked again.
-- Edition 2 tells Claude that the office's administrators often mistype
-- students' names in HolliHop.
ALTER TABLE sat_name_checks ADD COLUMN prompt smallint NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE sat_name_checks DROP COLUMN prompt;
