-- General pack controls, keyed by pack id. The rows of the Magento tables of
-- 0064 are copied once.

CREATE TABLE IF NOT EXISTS pack_domain_control (
  org_id text NOT NULL REFERENCES organization(id) ON DELETE CASCADE,
  pack_id text NOT NULL,
  domain text NOT NULL,
  risk_class smallint NOT NULL CHECK (risk_class BETWEEN 1 AND 2),
  enabled boolean NOT NULL DEFAULT true,
  auto_execute boolean NOT NULL DEFAULT false,
  caps jsonb NOT NULL DEFAULT '{}'::jsonb,
  scope jsonb NOT NULL DEFAULT '{}'::jsonb,
  updated_by_user_id text REFERENCES app_user(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (org_id, pack_id, domain)
);

CREATE TABLE IF NOT EXISTS pack_attribute_classification (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  org_id text NOT NULL REFERENCES organization(id) ON DELETE CASCADE,
  pack_id text NOT NULL,
  domain text NOT NULL,
  entity_type text NOT NULL,
  attribute text NOT NULL,
  risk_class smallint NOT NULL CHECK (risk_class BETWEEN 0 AND 2),
  category text NOT NULL CHECK (category IN ('financial', 'pii', 'content', 'operational')),
  rationale text NOT NULL DEFAULT '',
  reviewed boolean NOT NULL DEFAULT true,
  pack_default boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT pack_attribute_classification_identity_unique
    UNIQUE (org_id, pack_id, domain, entity_type, attribute)
);

CREATE INDEX IF NOT EXISTS pack_attribute_classification_lookup_idx
  ON pack_attribute_classification (org_id, pack_id, domain, entity_type);

CREATE TABLE IF NOT EXISTS pack_auto_rule (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  org_id text NOT NULL REFERENCES organization(id) ON DELETE CASCADE,
  pack_id text NOT NULL,
  name text NOT NULL,
  instruction text NOT NULL,
  domain text NOT NULL,
  action_kind text NOT NULL,
  compiled_policy jsonb NOT NULL DEFAULT '{}'::jsonb,
  daily_cap integer NOT NULL CHECK (daily_cap > 0),
  cooldown_seconds integer NOT NULL DEFAULT 0 CHECK (cooldown_seconds >= 0),
  enabled boolean NOT NULL DEFAULT false,
  suspended_reason text,
  last_fired_at timestamptz,
  created_by_user_id text REFERENCES app_user(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT pack_auto_rule_org_name_unique UNIQUE (org_id, pack_id, name)
);

CREATE INDEX IF NOT EXISTS pack_auto_rule_active_idx
  ON pack_auto_rule (org_id, pack_id, enabled, domain);

CREATE TABLE IF NOT EXISTS pack_handoff (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  org_id text NOT NULL REFERENCES organization(id) ON DELETE CASCADE,
  pack_id text NOT NULL,
  action_request_id uuid REFERENCES action_request(id) ON DELETE SET NULL,
  kind text NOT NULL,
  entity_ref text NOT NULL,
  status text NOT NULL DEFAULT 'draft'
    CHECK (status IN ('draft', 'ready_for_human', 'completed_by_human', 'cancelled')),
  draft jsonb NOT NULL DEFAULT '{}'::jsonb,
  evidence jsonb NOT NULL DEFAULT '{}'::jsonb,
  completed_by_user_id text REFERENCES app_user(id) ON DELETE SET NULL,
  completed_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS pack_handoff_org_status_idx
  ON pack_handoff (org_id, pack_id, status, created_at DESC);

INSERT INTO pack_domain_control
  (org_id, pack_id, domain, risk_class, enabled, auto_execute, caps, scope,
   updated_by_user_id, created_at, updated_at)
SELECT org_id, 'magento', domain, risk_class, enabled, auto_execute, caps, scope,
       updated_by_user_id, created_at, updated_at
  FROM magento_store_control
ON CONFLICT DO NOTHING;

INSERT INTO pack_attribute_classification
  (id, org_id, pack_id, domain, entity_type, attribute, risk_class, category,
   rationale, reviewed, pack_default, created_at, updated_at)
SELECT id, org_id, 'magento', domain, entity_type, attribute, risk_class, category,
       rationale, reviewed, pack_default, created_at, updated_at
  FROM magento_attribute_classification
ON CONFLICT DO NOTHING;

INSERT INTO pack_auto_rule
  (id, org_id, pack_id, name, instruction, domain, action_kind, compiled_policy,
   daily_cap, cooldown_seconds, enabled, suspended_reason, last_fired_at,
   created_by_user_id, created_at, updated_at)
SELECT id, org_id, 'magento', name, instruction, domain, action_kind, compiled_policy,
       daily_cap, cooldown_seconds, enabled, suspended_reason, last_fired_at,
       created_by_user_id, created_at, updated_at
  FROM magento_auto_rule
ON CONFLICT DO NOTHING;

INSERT INTO pack_handoff
  (id, org_id, pack_id, action_request_id, kind, entity_ref, status, draft,
   evidence, completed_by_user_id, completed_at, created_at, updated_at)
SELECT id, org_id, 'magento', action_request_id, kind, entity_ref, status, draft,
       evidence, completed_by_user_id, completed_at, created_at, updated_at
  FROM magento_financial_handoff
ON CONFLICT DO NOTHING;
