-- A change set whose request was rejected is cancelled.

UPDATE action_changeset c
   SET status = 'cancelled', updated_at = now()
  FROM action_request r
 WHERE r.id = c.action_request_id
   AND r.status = 'rejected'
   AND c.status IN ('draft', 'previewed', 'pending_approval');
