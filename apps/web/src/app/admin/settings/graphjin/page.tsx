"use client";

import { useCallback, useState, type ReactNode } from "react";
import Link from "next/link";
import AdminLoad from "@/app/admin/AdminLoad";
import { AdminShell } from "../../AdminShell";
import { buttonClassName } from "@/components/ui/button";
import { StatCard, StatGrid } from "@/components/ui/stat-card";
import ConfigHistory from "./ConfigHistory";
import ConfigPanels from "./ConfigPanels";
import SourceSecretsPanel, { type SourceSecretSummary } from "./SourceSecretsPanel";
import SourcesPanel from "./SourcesPanel";
import { Card } from "@/components/ui/card";

type Source = {
  id: string;
  name: string;
  label: string | null;
  kind: string;
  graphqlUrl: string;
  mcpUrl: string | null;
  authMode: string;
  isDefault: boolean;
  enabled: boolean;
  updatedAt: string | null;
};

export default function AdminGraphjinPage() {
  return (
    <AdminLoad title="Data sources" paths={["/api/v1/settings/data-sources", "/api/v1/settings/source-secrets"]}>
      {([sources, secrets]) => (
        <GraphjinSettings
          sources={[...(sources as { sources: Source[] }).sources].sort((a, b) => a.name.localeCompare(b.name))}
          initialSecrets={(secrets as { secrets: SourceSecretSummary[] }).secrets}
        />
      )}
    </AdminLoad>
  );
}

function GraphjinSettings({ sources, initialSecrets }: { sources: Source[]; initialSecrets: SourceSecretSummary[] }) {
  const [secrets, setSecrets] = useState(initialSecrets);
  const [changes, setChanges] = useState(0);
  const changed = useCallback(() => setChanges((n) => n + 1), []);
  const enabled = sources.filter((source) => source.enabled);
  const jwtCount = enabled.filter((source) => source.authMode === "jwt").length;

  return (
    <AdminShell
      title="Data sources"
      subtitle="The sources that OpenNeko reads, who reads each table, and each change of the config."
      back={{ href: "/admin/settings", label: "Settings" }}
    >
      <StatGrid label="DeepORG status">
        <StatCard label="Sources" value={sources.length} />
        <StatCard label="Enabled" value={enabled.length} />
        <StatCard
          label="JWT RBAC"
          value={enabled.length > 0 ? `${jwtCount}/${enabled.length}` : "0"}
          tone={enabled.length === 0 || jwtCount !== enabled.length ? "warn" : "ok"}
        />
      </StatGrid>

      <SourcesPanel secrets={secrets} onChanged={changed} />

      <SourceSecretsPanel initialSecrets={initialSecrets} onSecrets={setSecrets} />

      <ConfigPanels refreshKey={changes} />

      <ConfigHistory refreshKey={changes} onRestored={changed} />


      <Card as="section" className="settings-card">
        <div className="settings-card-head">
          <div>
            <h2 className="settings-card-title">DeepORG endpoints</h2>
            <p className="settings-card-copy">
              The DeepORG servers that OpenNeko calls, and how it signs in to each.
            </p>
          </div>
          <Link
            href="/admin/settings/data"
            className={buttonClassName({ size: "sm" })}
          >
            Edit endpoints
          </Link>
        </div>

        {sources.length === 0 ? (
          <p className="text-sm text-text2">No DeepORG endpoint yet.</p>
        ) : (
          <div className="overflow-x-auto">
            <table
              className="w-full border-collapse text-left text-sm"
              style={{ minWidth: 920 }}
            >
              <thead className="text-ui-caption text-text2">
                <tr>
                  <th className="whitespace-nowrap border-b border-border px-3 py-2 font-semibold">Source</th>
                  <th className="whitespace-nowrap border-b border-border px-3 py-2 font-semibold">Auth</th>
                  <th className="border-b border-border px-3 py-2 font-semibold">GraphQL</th>
                  <th className="border-b border-border px-3 py-2 font-semibold">MCP</th>
                  <th className="whitespace-nowrap border-b border-border px-3 py-2 font-semibold">Updated</th>
                </tr>
              </thead>
              <tbody>
                {sources.map((source) => (
                  <tr key={source.id} className="border-b border-border last:border-0">
                    <td className="whitespace-nowrap px-3 py-3 align-top">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-semibold text-text">{source.name}</span>
                        {source.isDefault ? <Badge tone="ok">default</Badge> : null}
                        {!source.enabled ? <Badge tone="warn">disabled</Badge> : null}
                      </div>
                      <div className="mt-1 text-xs text-text3">
                        {source.label ?? source.kind}
                      </div>
                    </td>
                    <td className="whitespace-nowrap px-3 py-3 align-top">
                      <Badge tone={source.authMode === "jwt" ? "ok" : "warn"}>
                        {source.authMode}
                      </Badge>
                    </td>
                    <td
                      className="max-w-[300px] px-3 py-3 align-top font-mono text-xs text-text2"
                      style={{ minWidth: 300 }}
                    >
                      <span className="break-all">{source.graphqlUrl}</span>
                    </td>
                    <td
                      className="max-w-[280px] px-3 py-3 align-top font-mono text-xs text-text2"
                      style={{ minWidth: 280 }}
                    >
                      <span className="break-all">{source.mcpUrl ?? "Not set"}</span>
                    </td>
                    <td className="whitespace-nowrap px-3 py-3 align-top text-text2">
                      {formatDate(source.updatedAt)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Card as="section" className="settings-card">
        <div className="settings-card-head">
          <div>
            <h2 className="settings-card-title">RBAC claims</h2>
            <p className="settings-card-copy">
              Claims minted for source-mode DeepORG requests.
            </p>
          </div>
        </div>
        <div className="grid gap-2 md:grid-cols-2">
          <Claim name="sub" value="actor user id or service" />
          <Claim name="role" value="admin, member, or service" />
          <Claim name="roles" value="array containing role" />
          <Claim name="org_id" value="OpenNeko organization id" />
          <Claim name="account_id" value="OpenNeko organization id" />
        </div>
      </Card>
    </AdminShell>
  );
}

function Badge({
  children,
  tone,
}: {
  children: ReactNode;
  tone: "ok" | "warn";
}) {
  return (
    <span
      className={`whitespace-nowrap rounded-md border px-2 py-0.5 text-ui-label font-semibold ${
        tone === "ok"
          ? "border-success-soft bg-bg text-text2"
          : "border-danger-soft bg-bg text-danger"
      }`}
    >
      {children}
    </span>
  );
}

function Claim({ name, value }: { name: string; value: string }) {
  return (
    <div className="rounded-[12px] border border-border bg-bg px-3 py-3">
      <div className="font-mono text-xs font-semibold text-text">{name}</div>
      <div className="mt-1 text-sm text-text2">{value}</div>
    </div>
  );
}

function formatDate(value: string | null): string {
  if (!value) return "Never";
  return new Date(value).toLocaleString("en-US", {
    year: "numeric",
    month: "short",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  });
}
