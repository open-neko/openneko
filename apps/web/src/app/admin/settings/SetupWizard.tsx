"use client";

import { useMemo, useState } from "react";
import EntryShell from "@/components/EntryShell";
import { toast } from "sonner";
import Select from "@/components/Select";
import { Button } from "@/components/ui/button";
import { Field, Input } from "@/components/ui/field";
import { Alert } from "@/components/ui/alert";
import { Card } from "@/components/ui/card";

type ProviderOption = { value: string; label: string; description: string };
type ProviderField = {
  key: string;
  label: string;
  kind: "text" | "secret" | "url";
  required?: boolean;
  placeholder?: string;
  help?: string;
};

type ProviderConfig = {
  scope: "primary" | "research";
  source: "org" | "env" | "default";
  provider: string;
  model: string;
  enabled: boolean;
  config: Record<string, unknown>;
  secretStatus: Record<string, string>;
};

type SettingsPayload = {
  primary: ProviderConfig;
  research: ProviderConfig;
  options: {
    primary: readonly ProviderOption[];
    research: readonly ProviderOption[];
  };
  defaults: {
    primary: Record<string, string>;
    research: Record<string, string>;
  };
  fields: {
    primary: Record<string, ProviderField[]>;
    research: Record<string, ProviderField[]>;
  };
};

type AgentSettingsPayload = {
  agent: {
    source: "org" | "default";
    globalCap: number;
  };
  defaults: { globalCap: number };
};

type DataSourcePayload = {
  source: "org" | "unset";
  kind: string;
  graphqlUrl: string;
  mcpUrl: string;
  label: string;
  /** Set when this install runs its own DeepORG. */
  builtin?: { inUse: boolean };
};

type Initial = {
  dataSource: DataSourcePayload;
  providers: SettingsPayload;
  agent: AgentSettingsPayload;
  passwordChanged: boolean;
};

// "Password" is shown only when the admin has not picked one yet. "Data" is
// shown only when the install has no DeepORG of its own. The rest of the
// setup is a chat with the default bot.
export default function SetupWizard({ initial }: { initial: Initial }) {
  const hasBuiltin = Boolean(initial.dataSource.builtin);
  const STEPS = [...(initial.passwordChanged ? [] : ["Password"]), ...(hasBuiltin ? [] : ["Data"]), "Agent"];

  const [step, setStep] = useState(0);

  // Step 0 (only shown when initial.passwordChanged === false): set DB password.
  const [newPassword, setNewPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [savingPassword, setSavingPassword] = useState(false);

  type StepName = "password" | "data" | "agent";
  const stepName = (STEPS[step] ?? STEPS[0]).toLowerCase() as StepName;

  // Step 1: data source — one root URL, /api/v1/{graphql,mcp} derived on save.
  // Pre-fill a saved data source when one exists. Without a seed row, local dev
  // falls back to localhost and Docker installs can enter the Compose service URL.
  const [data, setData] = useState({
    rootUrl: deriveRoot(initial.dataSource.graphqlUrl),
    label: initial.dataSource.label || "primary",
  });
  const dataBody = () => ({ ...deriveEndpoints(data.rootUrl), label: data.label });
  const dataReady = Boolean(data.rootUrl.trim());
  const [savingData, setSavingData] = useState(false);
  const [testingData, setTestingData] = useState(false);

  // Step 2: agent + primary provider
  const [concurrentJobs, setConcurrentJobs] = useState(
    String(initial.agent.agent.globalCap),
  );
  const [primary, setPrimary] = useState({
    provider: initial.providers.primary.provider,
    model: initial.providers.primary.model,
    config: stringRecord(initial.providers.primary.config),
    secrets: {} as Record<string, string>,
  });
  const [savingPrimary, setSavingPrimary] = useState(false);


  // Per-step inline validation errors. Cleared when the user edits the
  // step's inputs or moves to a different step.
  const [dataError, setDataError] = useState<string | null>(null);
  const [primaryError, setPrimaryError] = useState<string | null>(null);

  const providerOptions = useMemo<ProviderOption[]>(() => {
    return [...initial.providers.options.primary];
  }, [initial.providers.options.primary]);

  const primaryFields: ProviderField[] =
    initial.providers.fields.primary[primary.provider] ?? [];

  const onPrimaryProviderChange = (next: string) => {
    setPrimary({
      provider: next,
      model: initial.providers.defaults.primary[next] ?? "",
      config: {},
      secrets: {},
    });
  };

  // ---------------- Password step actions ----------------

  async function savePasswordAndAdvance() {
    setSavingPassword(true);
    try {
      const res = await fetch("/api/v1/admin/change-password", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ password: newPassword }),
      });
      const body = await res.json();
      if (!res.ok) throw new Error(body.error ?? "Password change failed");
      toast.success("Database password updated.");
      setNewPassword("");
      setConfirmPassword("");
      setStep(step + 1);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSavingPassword(false);
    }
  }

  // ---------------- Step 1 actions ----------------

  async function testData() {
    setTestingData(true);
    try {
      const res = await fetch("/api/v1/settings/data-source/test", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(dataBody()),
      });
      const body = await res.json();
      if (!res.ok) throw new Error(body.error ?? "Test failed");
      toast.success(
        body.mcpOk === false
          ? "GraphQL reachable. MCP unreachable."
          : "Connection looks good.",
      );
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setTestingData(false);
    }
  }

  async function saveDataAndAdvance() {
    setSavingData(true);
    setDataError(null);
    try {
      // Gate: live connectivity test before save. Reuses the same endpoint
      // the explicit Test button uses; on failure we surface the error
      // inline and DO NOT save — the user shouldn't move past a step with
      // a broken URL only to fail mid-onboarding minutes later.
      const testRes = await fetch("/api/v1/settings/data-source/test", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(dataBody()),
      });
      const testBody = await testRes.json().catch(() => ({}));
      if (!testRes.ok) {
        throw new Error(testBody.error ?? "Connection test failed.");
      }
      const res = await fetch("/api/v1/settings/data-source", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(dataBody()),
      });
      const body = await res.json();
      if (!res.ok) throw new Error(body.error ?? "Save failed");
      toast.success(
        testBody.mcpOk === false
          ? "Data source saved. (MCP unreachable, fine for the agent path.)"
          : "Data source saved.",
      );
      setStep(step + 1);
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setDataError(msg);
    } finally {
      setSavingData(false);
    }
  }

  // ---------------- Step 2 actions ----------------

  async function savePrimaryAndAdvance() {
    setSavingPrimary(true);
    setPrimaryError(null);
    try {
      // Gate: validate the provider key with a real one-shot LLM call
      // BEFORE saving anything. A bad key would otherwise pass step 2
      // silently and only manifest minutes later as a failed
      // business_profile_build job — surfacing the error here saves
      // the user from a long-tail failure.
      const testRes = await fetch("/api/v1/settings/provider/test", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          scope: "primary",
          provider: primary.provider,
          model: primary.model,
          enabled: true,
          config: primary.config,
          secrets: primary.secrets,
        }),
      });
      const testBody = await testRes.json().catch(() => ({}));
      if (!testRes.ok) {
        throw new Error(testBody.error ?? "Provider test failed.");
      }
      // Save worker-wide agent concurrency.
      const cap = Number(concurrentJobs) || initial.agent.defaults.globalCap;
      const agentRes = await fetch("/api/v1/settings/agent", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ globalCap: cap }),
      });
      if (!agentRes.ok) {
        const body = await agentRes.json();
        throw new Error(body.error ?? "Agent settings save failed");
      }
      // Save primary provider (with secrets)
      const providerRes = await fetch("/api/v1/settings/provider", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          scope: "primary",
          provider: primary.provider,
          model: primary.model,
          enabled: true,
          config: primary.config,
          secrets: primary.secrets,
        }),
      });
      const providerBody = await providerRes.json();
      if (!providerRes.ok) {
        throw new Error(providerBody.error ?? "Primary provider save failed");
      }
      await finish();
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setPrimaryError(msg);
    } finally {
      setSavingPrimary(false);
    }
  }

  // The model is saved: mark the setup done and open the chat, where the
  // default bot runs the rest of the setup.
  async function finish() {
    if (hasBuiltin) {
      const res = await fetch("/api/v1/settings/data-source", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ builtin: true, label: data.label }),
      });
      const body = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(body.error ?? "The data engine was not saved.");
    }
    const res = await fetch("/api/v1/settings/finish", { method: "POST" });
    const body = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(body.error ?? "Finish failed");
    // A full page load, so the chat reads the new setup state.
    window.location.assign("/chat");
  }

  // ---------------- Render ----------------

  return (
    <EntryShell
      className="setup-entry-shell"
      title="Set up OpenNeko."
      description="Choose the AI model that does the work. Neko then takes you through the rest of the setup in a chat."
      steps={STEPS.length > 1 ? STEPS : undefined}
      currentStep={step}
    >
      {stepName === "password" && (
        <Step
          title="Choose a database password"
          description="OpenNeko's storage ships with a default password. Pick something only you know. You won't need to enter it again."
        >
          <Field
            label="New password (min 8 chars)"
            htmlFor="setup-new-password"
          >
            <Input
              id="setup-new-password"
              type="password"
              value={newPassword}
              autoComplete="new-password"
              onChange={(e) => setNewPassword(e.target.value)}
            />
          </Field>
          <Field
            label="Confirm password"
            htmlFor="setup-confirm-password"
            error={
              confirmPassword.length > 0 && confirmPassword !== newPassword
                ? "Passwords don't match."
                : undefined
            }
          >
            <Input
              id="setup-confirm-password"
              type="password"
              value={confirmPassword}
              autoComplete="new-password"
              onChange={(e) => setConfirmPassword(e.target.value)}
            />
          </Field>
          <div className="flex justify-end gap-2.5 mt-5 max-[720px]:flex-col max-[720px]:items-stretch [&>button]:max-[720px]:w-full">
            <Button
              variant="primary"
              onClick={savePasswordAndAdvance}
              disabled={
                savingPassword ||
                newPassword.length < 8 ||
                newPassword !== confirmPassword
              }
            >
              {savingPassword ? "Saving…" : "Continue"}
            </Button>
          </div>
        </Step>
      )}

      {stepName === "data" && (
        <Step
          title="Connect your data"
          description="OpenNeko reads your company data through DeepORG, its data engine."
        >
          <Field
            label="DeepORG URL *"
            htmlFor="setup-graphjin-url"
            hint="Just the base URL. OpenNeko handles the GraphQL and MCP endpoints automatically."
          >
            <Input
              id="setup-graphjin-url"
              value={data.rootUrl}
              placeholder="https://deeporg.example.com"
              onChange={(e) => {
                setDataError(null);
                setData((p) => ({ ...p, rootUrl: e.target.value }));
              }}
            />
          </Field>
          <Field label="Label" htmlFor="setup-data-label">
            <Input
              id="setup-data-label"
              value={data.label}
              placeholder="primary"
              onChange={(e) =>
                setData((p) => ({ ...p, label: e.target.value }))
              }
            />
          </Field>
          <InlineError message={dataError} />
          <div className="flex justify-end gap-2.5 mt-5 max-[720px]:flex-col max-[720px]:items-stretch [&>button]:max-[720px]:w-full">
            <Button onClick={testData} disabled={testingData || !dataReady}>
              {testingData ? "Testing…" : "Test connection"}
            </Button>
            <Button
              variant="primary"
              onClick={saveDataAndAdvance}
              disabled={savingData || !dataReady}
            >
              {savingData ? "Saving…" : "Continue"}
            </Button>
          </div>
        </Step>
      )}

      {stepName === "agent" && (
        <Step
          title="Choose the AI model"
          description="Pick the provider and the model that your bots use, and enter the key from that provider."
        >
          <div className="settings-grid">
            <Field label="Provider">
              <Select
                value={primary.provider}
                onChange={onPrimaryProviderChange}
                options={providerOptions}
                ariaLabel="Primary provider"
              />
            </Field>
            <Field label="Model" htmlFor="setup-primary-model">
              <Input
                id="setup-primary-model"
                value={primary.model}
                onChange={(e) =>
                  setPrimary((p) => ({ ...p, model: e.target.value }))
                }
              />
            </Field>
          </div>

          {primaryFields.map((field) => (
            <ProviderFieldInput
              key={field.key}
              field={field}
              value={
                field.kind === "secret"
                  ? (primary.secrets[field.key] ?? "")
                  : ((primary.config[field.key] as string) ?? "")
              }
              onChange={(v) => {
                if (field.kind === "secret") {
                  setPrimary((p) => ({
                    ...p,
                    secrets: { ...p.secrets, [field.key]: v },
                  }));
                } else {
                  setPrimary((p) => ({
                    ...p,
                    config: { ...p.config, [field.key]: v },
                  }));
                }
              }}
            />
          ))}

          <Field
            label="Concurrent jobs"
            htmlFor="setup-concurrent-jobs"
            hint="How many agent turns run at the same time. Slack and Telegram messages run at most 3 turns at once. The change applies when you save."
          >
            <Input
              id="setup-concurrent-jobs"
              type="number"
              min={1}
              max={1000}
              value={concurrentJobs}
              onChange={(e) => setConcurrentJobs(e.target.value)}
            />
          </Field>

          <InlineError message={primaryError} />

          <div className="flex justify-end gap-2.5 mt-5 max-[720px]:flex-col max-[720px]:items-stretch [&>button]:max-[720px]:w-full">
            {step > 0 ? (
              <Button onClick={() => setStep(step - 1)} disabled={savingPrimary}>
                Back
              </Button>
            ) : null}
            <Button
              variant="primary"
              onClick={savePrimaryAndAdvance}
              disabled={savingPrimary}
            >
              {savingPrimary ? "Validating & saving…" : "Finish setup"}
            </Button>
          </div>
        </Step>
      )}

    </EntryShell>
  );
}

function Step({
  title,
  description,
  children,
}: {
  title: string;
  description: string;
  children: React.ReactNode;
}) {
  return (
    <Card as="section" className="settings-card">
      <div className="settings-card-head">
        <div>
          <h2 className="settings-card-title">{title}</h2>
          <p className="settings-card-copy">{description}</p>
        </div>
      </div>
      <div className="grid gap-4 mt-4">{children}</div>
    </Card>
  );
}

function InlineError({ message }: { message: string | null }) {
  if (!message) return null;
  return (
    <Alert
      variant="destructive"
      className="mt-3.5 rounded-2xl border border-danger/30 px-4 py-3.5 text-ui-body leading-[1.5]"
    >
      {message}
    </Alert>
  );
}

function ProviderFieldInput({
  field,
  value,
  onChange,
}: {
  field: ProviderField;
  value: string;
  onChange: (v: string) => void;
}) {
  const id = `setup-provider-${field.key}`;
  return (
    <Field
      label={`${field.label}${field.required ? " *" : ""}`}
      htmlFor={id}
      hint={field.help}
    >
      <Input
        id={id}
        type={field.kind === "secret" ? "password" : "text"}
        value={value}
        placeholder={field.placeholder}
        autoComplete={field.kind === "secret" ? "off" : undefined}
        spellCheck={false}
        onChange={(e) => onChange(e.target.value)}
      />
    </Field>
  );
}

function stringRecord(input: Record<string, unknown>): Record<string, string> {
  return Object.fromEntries(
    Object.entries(input).map(([k, v]) => [k, v == null ? "" : String(v)]),
  );
}

const GRAPHQL_SUFFIX = "/api/v1/graphql";
const MCP_SUFFIX = "/api/v1/mcp";

function deriveEndpoints(rootUrl: string): {
  graphqlUrl: string;
  mcpUrl: string;
} {
  const root = deriveRoot(rootUrl);
  return {
    graphqlUrl: `${root}${GRAPHQL_SUFFIX}`,
    mcpUrl: `${root}${MCP_SUFFIX}`,
  };
}

// Accept whatever the user pastes — bare root, trailing slash, or a full
// DeepORG endpoint URL — and reduce it to a clean root so deriveEndpoints
// can append the canonical suffixes without doubling them.
function deriveRoot(input: string): string {
  let s = input.trim().replace(/\/+$/, "");
  const lower = s.toLowerCase();
  if (lower.endsWith(GRAPHQL_SUFFIX)) s = s.slice(0, -GRAPHQL_SUFFIX.length);
  else if (lower.endsWith(MCP_SUFFIX)) s = s.slice(0, -MCP_SUFFIX.length);
  return s.replace(/\/+$/, "");
}
