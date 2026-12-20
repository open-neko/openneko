-- Each change set names the pack that made it. Rows with a request take the
-- pack of the request's action. Rows with no request belong to Magento when
-- the org has a Magento install.

ALTER TABLE action_changeset ADD COLUMN IF NOT EXISTS pack_id text;

UPDATE action_changeset c
   SET pack_id = i.pack_id
  FROM action_request r
  JOIN pack_artifact p ON p.org_id = r.org_id AND p.artifact_kind = 'action' AND p.target_ref = r.kind
  JOIN pack_install i ON i.id = p.pack_install_id
 WHERE c.pack_id IS NULL AND r.id = c.action_request_id;

UPDATE action_changeset c
   SET pack_id = 'magento'
 WHERE c.pack_id IS NULL
   AND c.action_request_id IS NULL
   AND EXISTS (SELECT 1 FROM pack_install i WHERE i.org_id = c.org_id AND i.pack_id = 'magento');

CREATE INDEX IF NOT EXISTS action_changeset_org_pack_idx ON action_changeset (org_id, pack_id, created_at DESC);
