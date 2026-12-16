"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import EntryShell from "@/components/EntryShell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";

/**
 * Per-user onboarding (CV3): every SSO identity describes its own role and
 * priorities. The agent reads that exact operator_profile on their runs.
 */
export default function PersonaStep({
  initialName,
  initialRoleTemplate,
  initialFocusAreas,
}: {
  initialName: string;
  initialRoleTemplate: string;
  initialFocusAreas: string[];
}) {
  const router = useRouter();
  const [name, setName] = useState(initialName);
  const [roleTemplate, setRoleTemplate] = useState(initialRoleTemplate);
  const [focusAreas, setFocusAreas] = useState(initialFocusAreas.join("\n"));
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async () => {
    setSubmitting(true);
    setError(null);
    try {
      const res = await fetch("/api/v1/settings/persona", {
        method: "PUT",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          name: name.trim(),
          roleTemplate: roleTemplate.trim(),
          focusAreas: focusAreas
            .split("\n")
            .map((area) => area.trim())
            .filter(Boolean),
        }),
      });
      if (!res.ok) throw new Error(`save failed (${res.status})`);
      router.push("/");
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setSubmitting(false);
    }
  };

  return (
    <EntryShell
      title="Say who you are."
      description="This belongs to your account. No other person’s workspace changes."
    >
      <div className="entry-section-head">
        <p className="entry-section-kicker">About you</p>
        <h2>Your name and your work</h2>
        <p>
          Your bot and the company agent use this in their work for you. You
          can change it later.
        </p>
      </div>
      <div className="entry-fields">
        <label className="entry-field">
          <span>Your name</span>
          <Input
            className="entry-control"
            value={name}
            maxLength={120}
            onChange={(event) => setName(event.target.value)}
            placeholder="Ada Okafor"
            autoComplete="name"
          />
        </label>
        <label className="entry-field">
          <span>Your job title</span>
          <Input
            className="entry-control"
            value={roleTemplate}
            maxLength={120}
            onChange={(event) => setRoleTemplate(event.target.value)}
            placeholder="Head of EU wholesale operations"
            autoComplete="organization-title"
          />
        </label>
        <label className="entry-field">
          <span>
            What needs your attention?{" "}
            <span className="entry-optional">Optional</span>
          </span>
          <Textarea
            className="entry-control"
            rows={5}
            value={focusAreas}
            onChange={(event) => setFocusAreas(event.target.value)}
            placeholder={
              "Stock-outs on top SKUs\nReorder lead times\nWholesale margin"
            }
          />
          <span className="entry-field-help">Add one priority per line.</span>
        </label>
        {error ? (
          <div className="entry-error" role="alert">
            {error}
          </div>
        ) : null}
      </div>
      <div className="entry-actions is-end">
        <Button
          variant="primary"
          size="lg"
          onClick={() => void submit()}
          disabled={submitting || !name.trim() || !roleTemplate.trim()}
        >
          {submitting ? "Saving…" : "Open my workspace"}
        </Button>
      </div>
    </EntryShell>
  );
}
