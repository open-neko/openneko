"use client";

import { useState } from "react";
import AppHeader from "@/components/AppHeader";
import PageHeading from "@/components/PageHeading";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, Input } from "@/components/ui/field";
import { Card } from "@/components/ui/card";

type DataSourcePayload = {
  source: "org" | "unset";
  kind: string;
  graphqlUrl: string;
  mcpUrl: string;
  label: string;
  /** Set when this install runs its own DeepORG. */
  builtin?: { inUse: boolean };
};

const GRAPHQL_SUFFIX = "/api/v1/graphql";
const MCP_SUFFIX = "/api/v1/mcp";

function deriveEndpoints(rootUrl: string): { graphqlUrl: string; mcpUrl: string } {
  const root = deriveRoot(rootUrl);
  return { graphqlUrl: `${root}${GRAPHQL_SUFFIX}`, mcpUrl: `${root}${MCP_SUFFIX}` };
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

export default function DataSourceForm({ initial }: { initial: DataSourcePayload }) {
  const [data, setData] = useState({
    rootUrl: initial.builtin?.inUse ? "" : deriveRoot(initial.graphqlUrl),
    label: initial.label || "primary",
  });
  const hasBuiltin = Boolean(initial.builtin);
  const [external, setExternal] = useState(!(initial.builtin?.inUse ?? false));
  const body = () =>
    hasBuiltin && !external ? { builtin: true, label: data.label } : { ...deriveEndpoints(data.rootUrl), label: data.label };
  const ready = (hasBuiltin && !external) || Boolean(data.rootUrl.trim());
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);

  async function test() {
    setTesting(true);
    try {
      const res = await fetch("/api/v1/settings/data-source/test", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body()),
      });
      const tested = await res.json();
      if (!res.ok) throw new Error(tested.error ?? "Test failed");
      toast.success(
        tested.mcpOk === false ? "GraphQL reachable. MCP unreachable." : "Connection looks good.",
      );
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setTesting(false);
    }
  }

  async function save() {
    setSaving(true);
    try {
      const res = await fetch("/api/v1/settings/data-source", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body()),
      });
      const saved = await res.json();
      if (!res.ok) throw new Error(saved.error ?? "Save failed");
      toast.success("Data source saved.");
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="root is-narrow">
      <AppHeader back={{ href: "/admin/settings", label: "Settings" }} />
      <PageHeading
        title="DeepORG server"
        description="OpenNeko reads your company data through DeepORG, its data engine."
      />

      <Card as="section" className="settings-card">
        <div className="grid gap-4">
          {hasBuiltin ? (
            <>
              {external ? null : (
                <p className="text-ui-body text-text2">
                  This install runs its own DeepORG. Add your databases under Data sources.
                </p>
              )}
              <Checkbox
                label="Use a DeepORG on another server"
                checked={external}
                onCheckedChange={(checked) => setExternal(checked === true)}
              />
            </>
          ) : null}
          {hasBuiltin && !external ? null : (
          <>
          <Field
            label="DeepORG URL *"
            htmlFor="graphjin-url"
            hint="Just the base URL. OpenNeko handles the GraphQL and MCP endpoints automatically."
          >
            <Input
              id="graphjin-url"
              value={data.rootUrl}
              placeholder="https://deeporg.example.com"
              onChange={(e) => setData((p) => ({ ...p, rootUrl: e.target.value }))}
            />
          </Field>
          <Field label="Label" htmlFor="data-source-label">
            <Input
              id="data-source-label"
              value={data.label}
              placeholder="primary"
              onChange={(e) => setData((p) => ({ ...p, label: e.target.value }))}
            />
          </Field>
          </>
          )}
        </div>
        <div className="flex justify-end gap-2.5 mt-5 max-[720px]:flex-col max-[720px]:items-stretch [&>button]:max-[720px]:w-full">
          <Button onClick={test} disabled={testing || !ready}>
            {testing ? "Testing…" : "Test connection"}
          </Button>
          <Button variant="primary" onClick={save} disabled={saving || !ready}>
            {saving ? "Saving…" : "Save settings"}
          </Button>
        </div>
      </Card>
    </div>
  );
}
