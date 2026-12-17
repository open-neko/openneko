"use client";

import { useEffect, useState } from "react";
import { toast } from "sonner";
import { Checkbox } from "@/components/ui/checkbox";
import { Disclosure } from "@/components/ui/disclosure";
import { Badge } from "@/components/ui/badge";
import { Card } from "@/components/ui/card";

type Payload = {
  enabled: boolean;
  source: "org" | "default";
};

export default function SkillLearnCard() {
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    let cancelled = false;
    void fetch("/api/v1/settings/skill-learn", { cache: "no-store" })
      .then(async (response) => {
        if (!response.ok) throw new Error(`HTTP ${response.status}`);
        return response.json() as Promise<Payload>;
      })
      .then((data) => {
        if (cancelled) return;
        setEnabled(data.enabled);
        setError(null);
      })
      .catch((cause: unknown) => {
        if (cancelled) return;
        setError(
          cause instanceof Error
            ? cause.message
            : "Skill learning could not be loaded.",
        );
      });
    return () => {
      cancelled = true;
    };
  }, []);

  async function onChange(next: boolean) {
    const previous = enabled;
    setEnabled(next);
    setSaving(true);
    try {
      const response = await fetch("/api/v1/settings/skill-learn", {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ enabled: next }),
      });
      if (!response.ok) {
        const body = (await response.json().catch(() => null)) as {
          error?: string;
        } | null;
        throw new Error(body?.error ?? `HTTP ${response.status}`);
      }
      toast.success(next ? "Skill learning is on." : "Skill learning is off.");
      setError(null);
    } catch (cause) {
      setEnabled(previous);
      const message =
        cause instanceof Error
          ? cause.message
          : "Skill learning could not be saved.";
      setError(message);
      toast.error(message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <Card as="section" className="settings-card">
      <div className="settings-card-head">
        <div className="min-w-0">
          <h2 className="settings-card-title">Skill learning</h2>
          <p className="settings-card-copy">
            When on, OpenNeko proposes a lesson from repeated skill use. The
            lesson reaches the skill only after an admin confirms it.
          </p>
        </div>
        {enabled === null ? null : (
          <Badge variant={enabled ? "success" : "muted"} className="self-start">
            {enabled ? "On" : "Off"}
          </Badge>
        )}
      </div>
      {error ? (
        <p className="mb-3 text-ui-body-sm text-danger">{error}</p>
      ) : null}
      {enabled === null && !error ? (
        <p className="text-ui-body-sm text-text3">Loading…</p>
      ) : (
        <Checkbox
          label="Learn from skill use"
          checked={enabled === true}
          disabled={saving || enabled === null}
          onCheckedChange={(checked) => void onChange(checked === true)}
        />
      )}
      <Disclosure title="What this changes" className="mt-4">
        <p className="m-0 text-ui-body-sm leading-[1.55] text-text2">
          After the same lesson shows up enough times, OpenNeko proposes a
          LEARNED.md overlay under Proposed team changes. An admin confirms or
          rejects it there. The overlay does not store customer data, and
          authored skill files stay as written. Off by default.
        </p>
      </Disclosure>
    </Card>
  );
}
