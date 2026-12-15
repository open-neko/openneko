"use client";

import { Suspense } from "react";
import { NekoAvatar, type NekoStyle } from "@neko/avatars/react";
import IntegrationsList from "@/app/integrations/IntegrationsList";
import { useIntegrationsData } from "@/app/integrations/load";
import { useNekoStyle } from "@/components/chat/neko-style";
import DensityToggle from "@/components/DensityToggle";
import { Button, ButtonLink } from "@/components/ui/button";
import { Segment, SegmentedControl } from "@/components/ui/tabs";
import { useSession } from "@/lib/session-client";
import { signOut } from "@/lib/sign-out";
import { ProfileClient } from "./ProfileClient";

const STYLE_LABELS: Record<NekoStyle, string> = { robot: "Robot", flat: "Flat", ink: "Ink" };

function Connections({ canSetUp }: { canSetUp: boolean }) {
  const loaded = useIntegrationsData();
  if (!loaded) return null;
  // Connections for the whole company stay in Company settings. This list holds the person's own.
  return (
    <IntegrationsList
      variant="chat"
      initial={{ workspace: [], connectors: loaded.connectors, personal: loaded.personal }}
      isAdmin={false}
      canSetUp={canSetUp}
    />
  );
}

function Display() {
  const { nekoStyle, setNekoStyle } = useNekoStyle();
  return (
    <section className="you-section" aria-labelledby="you-display">
      <h2 id="you-display" className="you-title">Display</h2>
      <div className="you-row">
        <span>The look of your bots</span>
        <SegmentedControl role="group" aria-label="The look of your bots">
          {(Object.keys(STYLE_LABELS) as NekoStyle[]).map((style) => (
            <Segment key={style} selected={nekoStyle === style} onClick={() => setNekoStyle(style)}>
              <NekoAvatar seed="neko" nekoStyle={style} size={22} animated={false} aria-hidden />
              <span>{STYLE_LABELS[style]}</span>
            </Segment>
          ))}
        </SegmentedControl>
      </div>
      <div className="you-row">
        <span>Rows on a screen</span>
        <DensityToggle />
      </div>
    </section>
  );
}

export default function ProfilePage() {
  const session = useSession();
  if (session === undefined) return null;
  const isAdmin = session?.role === "admin";
  return (
    <main className="you-page">
      <div className="chat-home-head">
        <h1 className="chat-home-title">You</h1>
        {session?.user?.email ? <span className="you-copy">{session.user.email}</span> : null}
      </div>
      <ProfileClient
        signInEnabled={Boolean(session?.authEnabled)}
        connections={
          <Suspense fallback={null}>
            <Connections canSetUp={isAdmin} />
          </Suspense>
        }
      />
      <Display />
      <div className="you-foot">
        {isAdmin ? <ButtonLink href="/admin">Company settings</ButtonLink> : null}
        {session?.authEnabled ? (
          <Button variant="ghost" onClick={() => void signOut()}>
            Sign out
          </Button>
        ) : null}
        <span className="you-version tabular-nums">OpenNeko {process.env.NEXT_PUBLIC_APP_VERSION ?? "0.0.0"}</span>
      </div>
    </main>
  );
}
