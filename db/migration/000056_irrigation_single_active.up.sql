-- A device can have at most one pending command and one active irrigation.
-- The service checks both before inserting, but two requests at the same
-- time could pass the check together; these indexes make the second insert
-- fail instead of leaving an active row that nothing ever closes.

-- Close the duplicates left by that race before the indexes go in: keep the
-- newest pending command and the newest active irrigation of each device.
UPDATE irrigation_commands c
SET status = 'TIMEOUT',
    processed_at = now(),
    error_message = 'Duplicate pending command'
WHERE c.status = 'PENDING'
  AND EXISTS (
    SELECT 1 FROM irrigation_commands n
    WHERE n.device_id = c.device_id
      AND n.status = 'PENDING'
      AND n.id > c.id
  );

UPDATE irrigation_actions a
SET status = 'FINALIZADO',
    finished_at = COALESCE(a.finished_at, now()),
    error_message = 'Duplicate active irrigation'
WHERE a.status = 'ATIVO'
  AND EXISTS (
    SELECT 1 FROM irrigation_actions n
    WHERE n.device_id = a.device_id
      AND n.status = 'ATIVO'
      AND n.id > a.id
  );

CREATE UNIQUE INDEX irrigation_commands_one_pending_per_device
  ON irrigation_commands (device_id)
  WHERE status = 'PENDING';

CREATE UNIQUE INDEX irrigation_actions_one_active_per_device
  ON irrigation_actions (device_id)
  WHERE status = 'ATIVO';
