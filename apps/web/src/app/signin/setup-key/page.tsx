"use client";

import { Suspense, useState } from "react";
import { useSearchParams } from "next/navigation";
import EntryShell from "@/components/EntryShell";
import { Button } from "@/components/ui/button";
import { FieldInput } from "@/components/ui/field";

const ERRORS: Record<string, string> = {
  wrong: "That setup key is not correct.",
  missing: "This OpenNeko has no setup key yet. Ask the person who installed it to set one.",
};

function SetupKeyBody() {
  const params = useSearchParams();
  const code = params.get("error");
  const error = code && Object.hasOwn(ERRORS, code) ? ERRORS[code] : null;
  const returnTo = params.get("returnTo") ?? "/";
  const onThisComputer = params.get("where") === "computer";
  const [key, setKey] = useState("");

  return (
    <EntryShell
      title="Finish your setup."
      description="Other computers can reach this OpenNeko, and sign-in is not on yet. Only a person with the setup key can open it."
    >
      <div className="entry-section-head">
        <p className="entry-section-kicker">First setup</p>
        <h2>Enter the setup key</h2>
        {onThisComputer ? (
          <p>
            On the computer that runs OpenNeko, the command <code>openneko setup-key</code> shows the key. Then turn on
            sign-in to finish setup.
          </p>
        ) : (
          <p>
            The place where you installed OpenNeko keeps the key. On a cloud install, it is in your secret store. Then
            turn on sign-in to finish setup.
          </p>
        )}
      </div>

      {error ? (
        <div className="entry-error" role="alert">
          {error}
        </div>
      ) : null}

      <form action="/api/v1/auth/setup-key" method="POST" className="entry-fields">
        <input
          data-ui-bespoke-reason="sign-in entry fields"
          type="hidden"
          name="returnTo"
          value={returnTo}
        />
        <FieldInput
          label="Setup key"
          hint="The key stops working after the first administrator signs in."
          type="password"
          name="key"
          value={key}
          onChange={(event) => setKey(event.target.value)}
          autoComplete="off"
          required
        />
        <Button type="submit" variant="primary" size="lg" className="w-full">
          Open OpenNeko
        </Button>
      </form>
    </EntryShell>
  );
}

export default function SetupKeyPage() {
  return (
    <Suspense fallback={null}>
      <SetupKeyBody />
    </Suspense>
  );
}
