"use client";

import Link from "next/link";
import { ArrowUpRight } from "lucide-react";
import AppHeader from "@/components/AppHeader";
import PageHeading from "@/components/PageHeading";
import SectionNav from "@/components/SectionNav";
import AdminLoad from "@/app/admin/AdminLoad";
import type { AdminOverview, SigninStatus } from "@/app/admin/page";
import SetupWizard from "./SetupWizard";
import ReleaseNotice from "./ReleaseNotice";
import { Card } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { SetupKeyNotice } from "./signin/SetupKeyNotice";

type WizardInitial = Parameters<typeof SetupWizard>[0]["initial"];

type SpendStatus = {
  limits: { warnPercent: number };
  org: { day: { spentUsd: number; heldUsd: number; limitUsd: number } };
  alerts: unknown[];
};

export default function SettingsPage() {
  return (
    <AdminLoad title="Workspace settings" paths={["/api/v1/admin/overview"]}>
      {([overview]) =>
        (overview as AdminOverview).setupComplete ? (
          <AdminLoad
            title="Workspace settings"
            paths={[
              "/api/v1/admin/signin/status",
              "/api/v1/admin/spend",
              "/api/v1/settings/install-policy",
            ]}
          >
            {([signin, spend, install]) => (
              <SettingsIndex
                overview={overview as AdminOverview}
                authGate={signin as SigninStatus}
                spend={spend as SpendStatus}
                allowGitUrlInstalls={
                  (install as { policy: { allowGitUrlInstalls: boolean } }).policy
                    .allowGitUrlInstalls
                }
              />
            )}
          </AdminLoad>
        ) : (
          <AdminLoad
            title="Workspace settings"
            paths={[
              "/api/v1/settings/data-source",
              "/api/v1/settings/provider",
              "/api/v1/settings/agent",
              "/api/v1/admin/change-password",
              "/api/v1/admin/signin/status",
            ]}
          >
            {([dataSource, providers, agent, password, signin]) => (
              <SetupWizard
                initial={
                  {
                    dataSource,
                    providers,
                    agent,
                    passwordChanged: (password as { changed: boolean }).changed,
                    signInRequired: Boolean((signin as { signInRequired?: boolean }).signInRequired),
                  } as WizardInitial
                }
              />
            )}
          </AdminLoad>
        )
      }
    </AdminLoad>
  );
}

function SettingsIndex({
  overview,
  authGate,
  spend,
  allowGitUrlInstalls,
}: {
  overview: AdminOverview;
  authGate: SigninStatus;
  spend: SpendStatus;
  allowGitUrlInstalls: boolean;
}) {
  const { dataReady, primaryReady, enabledSources, jwtSources } = overview;
  const liveProvider = authGate.provider?.pluginName ?? null;
  const pendingProvider = authGate.pending?.pluginName ?? null;
  const authStatus = (provider: "scalekit" | "magic-link") =>
    liveProvider === provider
      ? { status: "Live", statusTone: "success" as const }
      : pendingProvider === provider
        ? { status: "Setup pending", statusTone: "watch" as const }
        : { status: "Off", statusTone: "neutral" as const };
  const securityStatus = allowGitUrlInstalls
    ? { status: "Git-URL skills allowed", statusTone: "watch" as const }
    : { status: "Locked down", statusTone: "success" as const };

  type SettingsCard = {
    href: string;
    title: string;
    copy: string;
    status?: string;
    statusTone?: "success" | "watch" | "neutral";
  };
  const spentToday = spend.org.day.spentUsd + spend.org.day.heldUsd;
  const groups: Array<{ title: string; cards: SettingsCard[] }> = [
    {
      title: "Connections",
      cards: [
        {
          href: "/admin/settings/data",
          title: "DeepORG server",
          copy: "The data engine that OpenNeko reads your company data through.",
          status: dataReady ? "Connected" : "Not set",
          statusTone: dataReady ? "success" : "watch",
        },
        {
          href: "/admin/settings/packs",
          title: "Solution packs",
          copy: "Install and manage packs that connect OpenNeko to the applications your business runs on.",
        },
        {
          href: "/admin/settings/channels",
          title: "Channels",
          copy: "Slack, Telegram, and other places where people talk to OpenNeko. Each one turns on when its settings are saved.",
        },
        {
          href: "/admin/settings/graphjin",
          title: "Data sources",
          copy: "The sources that OpenNeko reads, who reads each table, and the history of the config.",
          status: enabledSources === 0 ? "No source" : `${jwtSources} of ${enabledSources} signed`,
          statusTone: enabledSources > 0 && jwtSources === enabledSources ? "success" : "watch",
        },
      ],
    },
    {
      title: "Agent",
      cards: [
        {
          href: "/admin/settings/agent",
          title: "Model and provider",
          copy: "The AI model OpenNeko uses, and the provider that runs it.",
          status: primaryReady ? "Ready" : "Model not set",
          statusTone: primaryReady ? "success" : "watch",
        },
        {
          href: "/admin/settings/models",
          title: "Models and task routes",
          copy: "More models, a model for each task, and a fallback model when a provider fails.",
        },
        {
          href: "/admin/settings/research",
          title: "Industry research",
          copy: "Optional research on your industry that OpenNeko runs during setup.",
          status: overview.researchOn ? "On" : "Off",
          statusTone: overview.researchOn ? "success" : "neutral",
        },
      ],
    },
    {
      title: "Access",
      cards: [
        {
          href: "/admin/settings/sso",
          title: "Single sign-on",
          copy: "People sign in with Okta, Entra ID, or another identity provider. Their groups map to roles.",
          ...authStatus("scalekit"),
        },
        {
          href: "/admin/settings/signin",
          title: "Email-link sign-in",
          copy: "Invited people sign in with a one-time link sent to their email.",
          ...authStatus("magic-link"),
        },
        {
          href: "/admin/settings/security",
          title: "Install policy",
          copy: "Whether operators can install community skills from git URLs.",
          ...securityStatus,
        },
      ],
    },
    {
      title: "Spending",
      cards: [
        {
          href: "/admin/settings/spend",
          title: "Spending limits",
          copy: "Caps on AI model spend per run, per hour, and per day.",
          status:
            spend.alerts.length > 0
              ? `${spend.alerts.length} open ${spend.alerts.length === 1 ? "alert" : "alerts"}`
              : `$${spentToday.toFixed(2)} of $${spend.org.day.limitUsd.toFixed(2)} today`,
          statusTone:
            spend.alerts.length > 0 || spentToday >= (spend.org.day.limitUsd * spend.limits.warnPercent) / 100
              ? "watch"
              : "success",
        },
        {
          href: "/admin/settings/workflows",
          title: "Workflow API",
          copy: "Owners of workflows that have none, and the public URL and budgets for workflows that other systems start through the API.",
          status: overview.customWorkflowBudget ? "Custom budget" : "Default budget",
          statusTone: "neutral",
        },
      ],
    },
    {
      title: "Support",
      cards: [
        {
          href: "/admin/settings/diagnosis",
          title: "Diagnosis report",
          copy: "A file that helps support find a fault. It holds no passwords, keys or customer data, and you read it before you send it.",
        },
      ],
    },
  ];

  return (
    <div className="root">
      <AppHeader back={{ href: "/admin", label: "Admin" }}>
        <SectionNav current="admin" />
      </AppHeader>
      <PageHeading
        title="Workspace settings"
        description="Connections, the agent, sign-in, spending and support for this workspace."
      />

      <ReleaseNotice />

      {groups.map((group) => (
        <section key={group.title} className="settings-index-group" aria-labelledby={`settings-${group.title}`}>
          <h2 id={`settings-${group.title}`} className="settings-index-group-title">
            {group.title}
          </h2>
          {group.title === "Access" && authGate.setupKeyOpen ? <SetupKeyNotice /> : null}
          <div className="settings-index-grid">
            {group.cards.map((card) => (
              <Card
                as={Link}
                key={card.href}
                href={card.href}
                variant="interactive"
                className="settings-index-card"
              >
                <div className="settings-index-card-top">
                  <h3 className="settings-card-title">{card.title}</h3>
                  <ArrowUpRight className="settings-index-card-arrow" aria-hidden="true" />
                </div>
                <p className="settings-card-copy">{card.copy}</p>
                {card.status ? (
                  <div className="settings-index-card-foot">
                    <Badge
                      variant={
                        card.statusTone === "success"
                          ? "success"
                          : card.statusTone === "watch"
                            ? "watch"
                            : "muted"
                      }
                    >
                      {card.status}
                    </Badge>
                  </div>
                ) : null}
              </Card>
            ))}
          </div>
        </section>
      ))}
    </div>
  );
}
