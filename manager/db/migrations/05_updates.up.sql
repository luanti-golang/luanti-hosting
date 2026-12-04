-- manager-wide settings an admin changes at runtime (key/value)
create table setting(
    key varchar(64) primary key not null,
    value text not null default ''
);

-- automatic updates: the image each agent and relay runs, as it reported it,
-- a per-node or per-relay version that overrides the global one, and the
-- last update problem reported
alter table node add column agent_image varchar(512) not null default '';
alter table node add column agent_version_override varchar(128) not null default ''; -- '' follows the global version
alter table node add column update_state varchar(32) not null default ''; -- '', UPDATING, FAILED
alter table node add column update_message text not null default '';

alter table relay add column relay_image varchar(512) not null default '';
alter table relay add column relay_version_override varchar(128) not null default '';
alter table relay add column update_state varchar(32) not null default '';
alter table relay add column update_message text not null default '';
