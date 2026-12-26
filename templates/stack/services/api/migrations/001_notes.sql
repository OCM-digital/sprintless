-- A note someone wrote in the app. The worker counts its words afterwards,
-- so words is empty until it has.
create table note (
  id uuid primary key default gen_random_uuid(),
  text text not null,
  words integer,
  created_at timestamptz not null default now()
);

-- What the API leaves for the worker: one row for each note to count.
create table job (
  id bigint generated always as identity primary key,
  note_id uuid not null references note (id) on delete cascade,
  done_at timestamptz
);
