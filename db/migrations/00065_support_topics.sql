-- +goose Up
-- The support topics the old MakonBook had (its migration 0031), so students
-- have them from the first day: each section's four domains and a review of
-- its mistakes, then the old "Test Strategy" topics, which ours keeps under
-- each subject because a topic here has one. An hour and 20 seats each, as
-- there. The office edits or adds to them in the admin panel; a topic already
-- there by name is left as it is.
INSERT INTO support_topics (subject, name, description, minutes, capacity, position) VALUES
    ('math', 'Algebra', 'Linear equations, inequalities, functions and systems', 60, 20, 1),
    ('math', 'Advanced Math', 'Equivalent expressions, nonlinear equations and functions', 60, 20, 2),
    ('math', 'Problem-Solving and Data Analysis', 'Ratios, rates, percentages, probability and data', 60, 20, 3),
    ('math', 'Geometry and Trigonometry', 'Area and volume, lines and angles, triangles, circles', 60, 20, 4),
    ('math', 'Review Math mistakes', 'The Math questions you got wrong, one by one', 60, 20, 5),
    ('math', 'Time management', 'Pacing through the Math modules', 60, 20, 6),
    ('math', 'Module strategy', 'How to work through the two modules', 60, 20, 7),
    ('math', 'Full test review', 'The Math of a mock test you took, question by question', 60, 20, 8),
    ('math', 'Other question', 'Anything else, told in your note', 60, 20, 9),
    ('english', 'Information and Ideas', 'Central ideas, details, command of evidence and inferences', 60, 20, 1),
    ('english', 'Craft and Structure', 'Words in context, text structure and purpose, cross-text connections', 60, 20, 2),
    ('english', 'Expression of Ideas', 'Rhetorical synthesis and transitions', 60, 20, 3),
    ('english', 'Standard English Conventions', 'Boundaries, form, structure and sense', 60, 20, 4),
    ('english', 'Review Reading and Writing mistakes', 'The Reading and Writing questions you got wrong, one by one', 60, 20, 5),
    ('english', 'Time management', 'Pacing through the Reading and Writing modules', 60, 20, 6),
    ('english', 'Module strategy', 'How to work through the two modules', 60, 20, 7),
    ('english', 'Full test review', 'The Reading and Writing of a mock test you took, question by question', 60, 20, 8),
    ('english', 'Other question', 'Anything else, told in your note', 60, 20, 9)
ON CONFLICT DO NOTHING;

-- +goose Down
-- Only the ones nothing was asked for or planned on.
DELETE FROM support_topics t
WHERE (t.subject, t.name) IN (
        ('math', 'Algebra'), ('math', 'Advanced Math'), ('math', 'Problem-Solving and Data Analysis'),
        ('math', 'Geometry and Trigonometry'), ('math', 'Review Math mistakes'), ('math', 'Time management'),
        ('math', 'Module strategy'), ('math', 'Full test review'), ('math', 'Other question'),
        ('english', 'Information and Ideas'), ('english', 'Craft and Structure'), ('english', 'Expression of Ideas'),
        ('english', 'Standard English Conventions'), ('english', 'Review Reading and Writing mistakes'),
        ('english', 'Time management'), ('english', 'Module strategy'), ('english', 'Full test review'),
        ('english', 'Other question'))
  AND NOT EXISTS (SELECT 1 FROM support_requests r WHERE r.topic_id = t.id)
  AND NOT EXISTS (SELECT 1 FROM support_sessions s WHERE s.topic_id = t.id);
