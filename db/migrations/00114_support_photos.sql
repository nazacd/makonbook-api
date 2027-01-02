-- +goose Up
-- The public photo of a support teacher (spec 37.10, 36.6). A photo they have
-- on the Employees page (spec 44) becomes it, where there is none yet: the
-- same hand-over as when an employee is joined to a teacher in the panel.
INSERT INTO teacher_portraits (teacher_id, photo_id)
SELECT coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = s.teacher_id), s.teacher_id), s.photo_id
FROM staff s
WHERE s.photo_id IS NOT NULL AND s.teacher_id IN (SELECT teacher_id FROM support_teachers)
ON CONFLICT DO NOTHING;
UPDATE staff SET photo_id = NULL WHERE photo_id IN (SELECT photo_id FROM teacher_portraits);

-- The office's page of a support teacher sets and removes it, and says so in their log.
ALTER TABLE support_log DROP CONSTRAINT support_log_action_check;
ALTER TABLE support_log ADD CONSTRAINT support_log_action_check
    CHECK (action IN ('added', 'changed', 'hours', 'photo', 'off', 'on', 'removed', 'attached', 'detached', 'joined', 'left_apart'));

-- +goose Down
DELETE FROM support_log WHERE action = 'photo';
ALTER TABLE support_log DROP CONSTRAINT support_log_action_check;
ALTER TABLE support_log ADD CONSTRAINT support_log_action_check
    CHECK (action IN ('added', 'changed', 'hours', 'off', 'on', 'removed', 'attached', 'detached', 'joined', 'left_apart'));
