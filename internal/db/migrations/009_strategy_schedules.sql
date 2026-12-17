-- Strategies of the earlier releases carried no time of day. The scheduler
-- fired them on its first scan of the day, which after midnight is just past
-- 00:00. Give every milestone and monthly strategy a concrete morning
-- schedule; an explicit cron expression is editable in the strategy dialog,
-- while a strategy without one keeps firing silently on the first scan.
--
-- The milestone keeps its daily rhythm at 09:00. The monthly summary keeps
-- the day the strategy already names, at 09:00. A cycle strategy stays on
-- its interval trigger, which the dialog keeps for that mode.
UPDATE strategies
SET cron_expr = '0 9 * * *'
WHERE type = 'milestone' AND COALESCE(cron_expr, '') = '';

UPDATE strategies
SET cron_expr = '0 9 ' || CASE WHEN monthly_day BETWEEN 1 AND 31 THEN monthly_day ELSE 1 END || ' * *'
WHERE type = 'monthly' AND COALESCE(cron_expr, '') = '';
