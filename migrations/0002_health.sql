-- +goose Up
CREATE TABLE checkins (
  id           TEXT PRIMARY KEY,
  user_sub     TEXT NOT NULL,
  checkin_date TEXT NOT NULL,
  mood   INTEGER NOT NULL CHECK (mood   BETWEEN 1 AND 5),
  energy INTEGER NOT NULL CHECK (energy BETWEEN 1 AND 5),
  sleep  INTEGER NOT NULL CHECK (sleep  BETWEEN 1 AND 5),
  stress INTEGER NOT NULL CHECK (stress BETWEEN 1 AND 5),
  note         TEXT CHECK (note IS NULL OR length(note) <= 280),
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  UNIQUE (user_sub, checkin_date)
) STRICT;

CREATE TABLE health_topics (
  id           TEXT PRIMARY KEY,
  title        TEXT NOT NULL,
  summary      TEXT NOT NULL,
  body_md      TEXT NOT NULL,
  category     TEXT NOT NULL,
  risk_codes   TEXT NOT NULL DEFAULT '[]',
  est_read_min INTEGER NOT NULL,
  version      INTEGER NOT NULL DEFAULT 1,
  published    INTEGER NOT NULL DEFAULT 1
) STRICT;

CREATE TABLE topic_progress (
  user_sub     TEXT NOT NULL,
  topic_id     TEXT NOT NULL REFERENCES health_topics(id),
  completed_at TEXT NOT NULL,
  PRIMARY KEY (user_sub, topic_id)
) STRICT;

CREATE TABLE quiz_results (
  id          TEXT PRIMARY KEY,
  user_sub    TEXT NOT NULL,
  topic_id    TEXT NOT NULL REFERENCES health_topics(id),
  score       INTEGER NOT NULL CHECK (score >= 0),
  total       INTEGER NOT NULL CHECK (total >= 1),
  attempt_ref TEXT NOT NULL,
  taken_at    TEXT NOT NULL,
  CHECK (score <= total),
  UNIQUE (user_sub, attempt_ref)
) STRICT;
CREATE INDEX quiz_results_user_topic ON quiz_results(user_sub, topic_id, taken_at);

CREATE TABLE bookmarks (
  id         TEXT PRIMARY KEY,
  user_sub   TEXT NOT NULL,
  source     TEXT NOT NULL CHECK (source IN ('tourism')),
  ref        TEXT NOT NULL CHECK (length(ref) BETWEEN 1 AND 100),
  created_at TEXT NOT NULL,
  UNIQUE (user_sub, source, ref)
) STRICT;

CREATE TABLE facilities (
  id            TEXT PRIMARY KEY,
  osm_id        TEXT NOT NULL,
  name          TEXT NOT NULL,
  type          TEXT NOT NULL CHECK (type IN ('hospital','clinic','puskesmas','doctor')),
  lat           REAL NOT NULL,
  lon           REAL NOT NULL,
  has_emergency INTEGER NOT NULL DEFAULT 0,
  opening_hours TEXT,
  fetched_at    TEXT NOT NULL
) STRICT;
CREATE INDEX facilities_geo ON facilities(lat, lon);

CREATE TABLE facility_cells (
  cell       TEXT PRIMARY KEY,
  fetched_at TEXT NOT NULL
) STRICT;

CREATE TABLE risk_rules (
  id             TEXT PRIMARY KEY,
  code           TEXT NOT NULL CHECK (code IN ('HEAT','RAIN','ALTITUDE')),
  condition_json TEXT NOT NULL,
  level          TEXT NOT NULL CHECK (level IN ('sedang','tinggi'))
) STRICT;

CREATE TABLE checklist_items (
  id        TEXT PRIMARY KEY,
  risk_code TEXT NOT NULL,
  level     TEXT NOT NULL,
  text      TEXT NOT NULL,
  topic_id  TEXT REFERENCES health_topics(id)
) STRICT;
-- +goose Down
DROP TABLE checklist_items; DROP TABLE risk_rules; DROP TABLE facility_cells; DROP TABLE facilities;
DROP TABLE bookmarks; DROP TABLE quiz_results; DROP TABLE topic_progress; DROP TABLE health_topics; DROP TABLE checkins;
