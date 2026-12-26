INSERT INTO subsite_groups (subsite_id, group_id, enabled)
SELECT s.id, g.id, TRUE FROM subsites s CROSS JOIN groups g
WHERE s.status <> 'closed' AND g.deleted_at IS NULL AND g.is_exclusive IS NOT TRUE
ON CONFLICT (subsite_id, group_id) DO NOTHING;

DELETE FROM subsite_groups sg USING groups g
WHERE sg.group_id = g.id AND g.is_exclusive;
