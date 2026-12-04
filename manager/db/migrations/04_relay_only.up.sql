-- every node is behind a relay: players reach servers only through it.
-- Direct nodes and their servers cannot be carried over (they have no relay
-- port and their agents publish host ports), so they are dropped.
delete from server where relay_id is null;
delete from node where relay_id is null;

-- node: no host ports any more, the relay is required
alter table node drop column port_range_start;
alter table node drop column port_range_end;
alter table node alter column relay_id set not null;
drop index node_relay_id;
create index node_relay_id on node(relay_id);

-- server: its only port is the public one on the relay, which the engine also
-- listens on inside its container
drop index server_node_port;
alter table server drop constraint server_relay_port_set;
drop index server_relay_port;
drop index server_relay_id;
alter table server drop column port;
alter table server rename column relay_port to port;
alter table server alter column port set not null;
alter table server alter column relay_id set not null;
create unique index server_relay_port on server(relay_id, port);
create index server_relay_id on server(relay_id);
create index server_node_id on server(node_id);

-- relay: mtui is only reachable through traefik, so HTTP routing is always on
alter table relay drop column http_enabled;
