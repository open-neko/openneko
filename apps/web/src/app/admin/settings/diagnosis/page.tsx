"use client";

import { useEffect, useState } from "react";
import AppHeader from "@/components/AppHeader";
import PageHeading from "@/components/PageHeading";
import SectionNav from "@/components/SectionNav";
import AdminOnly from "@/app/admin/AdminOnly";
import { Card } from "@/components/ui/card";
import { Button, ButtonLink } from "@/components/ui/button";
import { ActionGroup } from "@/components/ui/action-group";
import { Alert } from "@/components/ui/alert";

type Report = { report: string; fileName: string };

const HOLDS = [
  "The OpenNeko version, the install kind, the operating system and the processor type",
  "The health of each part of OpenNeko and of the scheduler",
  "The database update level",
  "The installed packs, their versions and their health",
  "The number of waiting and failed jobs, and the class of each recent error",
  "The names of the AI model providers and whether OpenNeko can reach them",
  "Counts, such as the number of users and data sources",
];

const REMOVES = [
  "The passwords, keys, tokens and connection addresses that it finds",
  "Email addresses, quoted text and data in brackets",
  "The text of an error that does not have a known safe form. The report keeps only the class of the error and the number of times.",
  "The names and addresses of your company systems. Each one shows as a short code, such as host-1a2b3c.",
];

export function DiagnosisPanel({
  create,
}: {
  create: () => Promise<Report>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [report, setReport] = useState<Report | null>(null);
  const [href, setHref] = useState<string | null>(null);

  useEffect(() => {
    if (!href) return;
    return () => URL.revokeObjectURL(href);
  }, [href]);

  const run = async () => {
    setBusy(true);
    setError(null);
    try {
      const next = await create();
      setReport(next);
      setHref(URL.createObjectURL(new Blob([next.report], { type: "text/plain;charset=utf-8" })));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Card as="section" className="settings-card" aria-labelledby="diagnosis-what">
        <h2 id="diagnosis-what" className="settings-card-title">
          OpenNeko removes secrets and customer data that it finds.
        </h2>
        <p className="settings-card-copy">
          OpenNeko makes the report on this install and sends it nowhere. Read all of it before you send it, and then you choose whether to send it to support.
        </p>
        <div className="mt-4 grid gap-4 sm:grid-cols-2">
          <div>
            <h3 className="font-display text-ui-body-sm font-bold text-text">What the report holds</h3>
            <ul className="mt-2 grid list-disc gap-1 pl-5 text-ui-body-sm text-text2">
              {HOLDS.map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
          </div>
          <div>
            <h3 className="font-display text-ui-body-sm font-bold text-text">What OpenNeko removes</h3>
            <ul className="mt-2 grid list-disc gap-1 pl-5 text-ui-body-sm text-text2">
              {REMOVES.map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
          </div>
        </div>
        <ActionGroup align="start" className="mt-5">
          <Button type="button" variant={report ? "secondary" : "primary"} disabled={busy} onClick={() => void run()}>
            {busy ? "Creating the report…" : report ? "Create a new report" : "Create a diagnosis report"}
          </Button>
          {report && href ? (
            <ButtonLink variant="primary" href={href} download={report.fileName}>
              Download the report
            </ButtonLink>
          ) : null}
        </ActionGroup>
        {busy ? (
          <p role="status" className="mt-3 text-ui-body-sm text-text2">
            OpenNeko checks each part of the install. This takes up to half a minute.
          </p>
        ) : null}
        {error ? (
          <Alert variant="destructive" className="mt-4">
            The report was not created: {error} Try again. If it fails again, run openneko doctor --report on the server.
          </Alert>
        ) : null}
      </Card>

      <Card as="section" className="settings-card mt-6" aria-labelledby="diagnosis-preview">
        <h2 id="diagnosis-preview" className="settings-card-title">Preview</h2>
        {report ? (
          <>
            <p className="settings-card-copy">This is the full report. Read all of it before you send it.</p>
            <Card variant="inset" padding="compact" className="mt-4 max-h-[60vh] overflow-auto">
              <pre className="m-0 whitespace-pre-wrap break-words font-mono text-ui-caption text-text">{report.report}</pre>
            </Card>
          </>
        ) : (
          <p className="settings-card-copy">No report yet. Create one to see it here.</p>
        )}
      </Card>
    </>
  );
}

async function createReport(): Promise<Report> {
  const res = await fetch("/api/v1/admin/diagnosis", { method: "POST", cache: "no-store" });
  if (!res.ok) {
    const body = (await res.json().catch(() => null)) as { error?: string } | null;
    throw new Error(body?.error ? `${body.error}.` : `OpenNeko answered with code ${res.status}.`);
  }
  return (await res.json()) as Report;
}

export default function DiagnosisPage() {
  return (
    <AdminOnly>
      <div className="root">
        <AppHeader back={{ href: "/admin/settings", label: "Settings" }}>
          <SectionNav current="admin" />
        </AppHeader>
        <PageHeading
          title="Diagnosis report"
          description="A file that helps support find a fault on this install."
        />
        <DiagnosisPanel create={createReport} />
      </div>
    </AdminOnly>
  );
}
