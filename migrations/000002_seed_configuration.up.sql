INSERT INTO plans(name,capacity,refill_rate) VALUES ('free',10,2),('premium',100,20);
INSERT INTO clients(id,name,plan_id)
 SELECT v.client,v.label,p.id FROM (VALUES
 ('client-001','Free Client','free'),('client-002','Premium Client','premium')
 ) v(client,label,plan) JOIN plans p ON p.name=v.plan;
INSERT INTO permissions(name) VALUES ('users:read'),('orders:read');
INSERT INTO plan_permissions
 SELECT p.id,m.id FROM plans p CROSS JOIN permissions m
 WHERE (p.name='premium' AND m.name IN ('users:read','orders:read'))
 OR (p.name='free' AND m.name='users:read');
INSERT INTO routes(name,method,path_pattern,strip_prefix,permission_id,algorithm)
 SELECT v.service,'GET','/api/'||v.service||'/{id}','/api',m.id,v.algorithm
 FROM (VALUES ('users','weighted_round_robin'),('orders','direct')) v(service,algorithm)
 JOIN permissions m ON m.name=v.service||':read';
INSERT INTO backends(route_id,url,weight)
 SELECT r.id,'http://localhost:'||v.port,v.weight FROM (VALUES
 ('users',8081,5),('users',8082,2),('users',8083,1),('orders',8084,1)
 ) v(service,port,weight) JOIN routes r ON r.name=v.service;
