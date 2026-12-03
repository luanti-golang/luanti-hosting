-- what the agent last reported for a node and its servers
alter table node add column revision_applied bigint not null default 0; -- desired revision the agent last applied

alter table server add column purge_data boolean not null default false; -- delete the world on removal instead of moving it to the trash
alter table server add column engine_state varchar(32) not null default ''; -- docker state of the engine container
alter table server add column engine_restarts int not null default 0;
alter table server add column engine_image varchar(256) not null default '';
alter table server add column ui_state varchar(32) not null default ''; -- docker state of the mtui container
alter table server add column ui_image varchar(256) not null default '';
alter table server add column status_updated bigint not null default 0; -- unix time of the last status report
