-- hosts with a public address that forward game and mtui traffic to nodes behind NAT
create table relay(
    id varchar(36) primary key not null, -- uuid, also the relay id
    name varchar(63) not null, -- dns label
    alias varchar(256) not null default '', -- display name
    state varchar(32) not null default 'CREATED', -- CREATED, ONLINE, OFFLINE, DISABLED
    token_hash varchar(128) not null default '', -- hash of the relay secret
    registration_token_hash varchar(128) not null default '', -- hash of the one-time registration token
    registration_expires bigint not null default 0, -- unix time
    public_ipv4 varchar(32) not null default '',
    public_ipv6 varchar(128) not null default '',
    relay_version varchar(64) not null default '',
    last_seen bigint not null default 0, -- unix time of the last heartbeat
    tunnel_port int not null default 7400, -- tcp and udp port agents connect to
    tunnel_cert_fingerprint varchar(128) not null default '', -- sha256 of the relay's tunnel certificate
    port_range_start int not null default 30000, -- public udp ports for relayed servers
    port_range_end int not null default 30999,
    http_enabled boolean not null default true, -- route mtui over https through traefik
    desired_revision bigint not null default 1, -- incremented on every change to the relay's desired state
    revision_applied bigint not null default 0, -- desired revision the relay last applied
    created bigint not null, -- unix time
    constraint relay_port_range check (port_range_start > 0 and port_range_end <= 65535 and port_range_start <= port_range_end),
    constraint relay_tunnel_port check (tunnel_port > 0 and tunnel_port <= 65535)
);

create unique index relay_name on relay(name);

-- a node is direct (null) or behind a relay
alter table node add column relay_id varchar(36) references relay(id) on delete restrict;
alter table node add column tunnel_cert_fingerprint varchar(128) not null default ''; -- reported by the agent
-- what the relay last reported about the node's tunnel
alter table node add column tunnel_connected boolean not null default false;
alter table node add column tunnel_since bigint not null default 0; -- unix time
alter table node add column tunnel_rx_bytes bigint not null default 0;
alter table node add column tunnel_tx_bytes bigint not null default 0;
create index node_relay_id on node(relay_id) where relay_id is not null;

-- relay_id is a copy of the node's relay, so the port constraint can live on this table
alter table server add column relay_id varchar(36) references relay(id) on delete restrict;
alter table server add column relay_port int; -- public udp port on the relay
alter table server add column relay_state varchar(32) not null default ''; -- route status the relay last reported
alter table server add column relay_message varchar(1024) not null default '';
alter table server add constraint server_relay_port_set check ((relay_id is null) = (relay_port is null));
create unique index server_relay_port on server(relay_id, relay_port) where relay_id is not null;
create index server_relay_id on server(relay_id) where relay_id is not null;

alter table audit_log add column relay_id varchar(36); -- optional
