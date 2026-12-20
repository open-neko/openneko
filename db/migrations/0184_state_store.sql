-- The shared stores of an install that runs more than one copy of web, for
-- example on a serverless container platform. A laptop install leaves these
-- tables empty.

-- The secrets document, sealed with the install's secret key.
create table if not exists state_secret (
  name text primary key,
  body text not null default '',
  version bigint not null default 0,
  updated_at timestamptz not null default now()
);

-- One row for each file of a shared folder. The bucket holds the content
-- under its SHA-256. A higher seq is a later change.
create sequence if not exists state_file_seq;

create table if not exists state_file (
  folder text not null,
  path text not null,
  sha256 text not null default '',
  size bigint not null default 0,
  mode integer not null default 420,
  deleted boolean not null default false,
  seq bigint not null,
  updated_at timestamptz not null default now(),
  primary key (folder, path)
);

create index if not exists state_file_folder_seq_idx on state_file (folder, seq);
