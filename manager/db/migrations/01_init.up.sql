-- registered users (local or oauth)
create table public.user(
    id varchar(36) primary key not null, -- uuid
    name varchar(128) not null, -- username
    hash varchar(256) not null default '', -- bcrypt hash, local users only
    type varchar(32) not null, -- LOCAL, GITHUB, DISCORD, CDB
    external_id varchar(128) not null default '', -- id at the oauth provider
    role varchar(32) not null default 'USER', -- USER, ADMIN
    mail varchar(256) not null default '',
    created bigint not null, -- unix time
    lastlogin bigint not null default 0 -- unix time
);

create unique index user_name on public.user(name);
create unique index user_type_external_id on public.user(type, external_id) where external_id <> '';

-- docker hosts running an agent
create table node(
    id varchar(36) primary key not null, -- uuid, also the agent id
    name varchar(63) not null, -- dns label
    alias varchar(256) not null default '', -- display name
    state varchar(32) not null default 'CREATED', -- CREATED, ONLINE, OFFLINE, DISABLED
    token_hash varchar(128) not null default '', -- hash of the agent secret
    registration_token_hash varchar(128) not null default '', -- hash of the one-time registration token
    registration_expires bigint not null default 0, -- unix time
    ipv4 varchar(32) not null default '',
    ipv6 varchar(128) not null default '',
    agent_version varchar(64) not null default '',
    docker_version varchar(64) not null default '',
    last_seen bigint not null default 0, -- unix time of the last heartbeat
    max_servers int not null default 10,
    port_range_start int not null default 30000,
    port_range_end int not null default 30999,
    desired_revision bigint not null default 1, -- incremented on every change to the node's desired state
    created bigint not null, -- unix time
    constraint node_port_range check (port_range_start > 0 and port_range_end <= 65535 and port_range_start <= port_range_end)
);

create unique index node_name on node(name);

-- luanti servers (engine + mtui) on a node
create table server(
    id varchar(36) primary key not null, -- uuid
    user_id varchar(36) not null references public.user(id) on delete cascade,
    node_id varchar(36) not null references node(id) on delete restrict,
    name varchar(64) not null, -- display name
    dns_name varchar(63) not null, -- dns label
    port int not null, -- udp (engine) and tcp (mtui) port on the node
    engine_version varchar(64) not null, -- luanti engine image tag
    ui_version varchar(64) not null, -- mtui image tag
    jwt_key varchar(64) not null, -- mtui jwt key
    mtui_mod_key varchar(64) not null, -- shared key between engine mod and mtui
    admin varchar(32) not null default 'admin', -- in-game admin name
    state varchar(32) not null default 'CREATED', -- CREATED, PROVISIONING, SETUP, RUNNING, ERROR, REMOVING, REMOVED
    status_message varchar(1024) not null default '',
    created bigint not null -- unix time
);

create unique index server_dns_name on server(dns_name);
create unique index server_node_port on server(node_id, port);
create index server_user_id on server(user_id);

create table audit_log(
    id varchar(36) primary key not null, -- uuid
    type varchar(64) not null,
    user_id varchar(36), -- optional: agent/system events have no user
    node_id varchar(36), -- optional
    server_id varchar(36), -- optional
    message varchar(1024) not null default '',
    timestamp bigint not null -- unix time
);

create index audit_log_search on audit_log(timestamp, type, user_id);
