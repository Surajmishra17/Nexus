-- Refuse rollback when credentials or custom dependencies would be orphaned.
DELETE FROM backends USING routes r WHERE route_id=r.id AND
 ((r.name='users' AND url IN ('http://localhost:8081','http://localhost:8082','http://localhost:8083'))
 OR (r.name='orders' AND url='http://localhost:8084'));
DELETE FROM routes WHERE name IN ('users','orders');
DELETE FROM plan_permissions USING plans p, permissions m
 WHERE plan_id=p.id AND permission_id=m.id AND
 ((p.name='premium' AND m.name IN ('users:read','orders:read')) OR (p.name='free' AND m.name='users:read'));
DELETE FROM permissions WHERE name IN ('users:read','orders:read');
DELETE FROM clients WHERE id IN ('client-001','client-002');
DELETE FROM plans WHERE name IN ('free','premium');
