-- The built-in strategies are marked as such, so the interface can tell
-- them apart from the ones the user wrote and offer a reset that puts the
-- default settings back. The three strategies seeded by migration 001 are
-- the built-ins; a database where one of them was already deleted keeps
-- the remaining ones marked and leaves the user's own strategies alone.
ALTER TABLE strategies ADD COLUMN builtin INTEGER NOT NULL DEFAULT 0;
UPDATE strategies SET builtin = 1
WHERE (id = 1 AND name = '默认里程碑提醒' AND type = 'milestone')
   OR (id = 2 AND name = '月度汇总' AND type = 'monthly')
   OR (id = 3 AND name = '周期循环提醒' AND type = 'cycle');

-- A queued message points at the strategy that produced it, so the strategy
-- card can show its latest result and link to its own push records even
-- after the strategy is renamed. Deleting the strategy keeps the record
-- with the link cleared; the strategy_name column already holds the text.
ALTER TABLE notification_outbox ADD COLUMN strategy_id INTEGER REFERENCES strategies(id) ON DELETE SET NULL;
UPDATE notification_outbox SET strategy_id = (
  SELECT s.id FROM strategies s WHERE s.name = notification_outbox.strategy_name ORDER BY s.id LIMIT 1
) WHERE strategy_id IS NULL AND strategy_name <> '';
CREATE INDEX IF NOT EXISTS idx_outbox_strategy ON notification_outbox(strategy_id, id DESC);
