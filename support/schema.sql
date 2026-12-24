CREATE TABLE IF NOT EXISTS requests (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  id TEXT UNIQUE NOT NULL,
  owner_hash TEXT NOT NULL,
  kind TEXT NOT NULL CHECK(kind IN ('idea','fault')),
  locale TEXT NOT NULL,
  version TEXT NOT NULL,
  title TEXT NOT NULL,
  body TEXT NOT NULL,
  stage TEXT NOT NULL,
  code TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'review',
  response TEXT NOT NULL DEFAULT '',
  release TEXT NOT NULL DEFAULT '',
  revision INTEGER NOT NULL DEFAULT 1,
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS by_status ON requests(status,seq);
CREATE INDEX IF NOT EXISTS by_kind ON requests(kind,seq);
