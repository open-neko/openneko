"use client";

import { Suspense, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import OnboardingUnavailable from "./OnboardingUnavailable";
import PersonaStep from "./PersonaStep";

type OnboardingLoadResult =
  | { kind: "settings" }
  | {
      kind: "persona";
      initialName?: string;
      initialRoleTemplate: string;
      initialFocusAreas: string[];
    }
  | { kind: "workspace_pending" }
  | { kind: "wizard" }
  | { kind: "error" };

export default function OnboardingPage() {
  const router = useRouter();
  const [result, setResult] = useState<OnboardingLoadResult | null>(null);

  useEffect(() => {
    let cancelled = false;
    void fetch("/api/v1/onboarding/wizard", { cache: "no-store" })
      .then(async (res) => {
        if (!res.ok) return { kind: "error" as const };
        return (await res.json()) as OnboardingLoadResult;
      })
      .catch(() => ({ kind: "error" as const }))
      .then((loaded) => {
        if (cancelled) return;
        if (loaded.kind === "settings") {
          router.replace("/admin/settings");
          return;
        }
        // The default bot asks about the company in its chat.
        if (loaded.kind === "wizard") {
          router.replace("/chat");
          return;
        }
        setResult(loaded);
      });
    return () => {
      cancelled = true;
    };
  }, [router]);

  if (!result || result.kind === "settings" || result.kind === "wizard") {
    return null;
  }

  if (result.kind === "error") {
    return <OnboardingUnavailable />;
  }

  if (result.kind === "persona") {
    return (
      <Suspense fallback={null}>
        <PersonaStep
          initialName={result.initialName ?? ""}
          initialRoleTemplate={result.initialRoleTemplate}
          initialFocusAreas={result.initialFocusAreas}
        />
      </Suspense>
    );
  }

  return <OnboardingUnavailable mode="workspace" />;
}
