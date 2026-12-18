-- A lightweight renewal follow-up record per device: who is handling the
-- renewal, how far it has progressed, the expected amount and the next date
-- to check back. It is optional; a device without a row is treated as "未联系".
CREATE TABLE IF NOT EXISTS renewal_followups (
  device_id INTEGER PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
  status TEXT NOT NULL DEFAULT 'not_contacted' CHECK(status IN ('not_contacted','contacted','quoting','renewed','abandoned')),
  owner TEXT NOT NULL DEFAULT '',
  estimated_amount_cents INTEGER NOT NULL DEFAULT 0 CHECK(estimated_amount_cents >= 0),
  next_follow_up TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_followups_next ON renewal_followups(next_follow_up);
CREATE INDEX IF NOT EXISTS idx_followups_status ON renewal_followups(status);
