"use client";

import { Suspense } from "react";
import IntegrationsList from "./IntegrationsList";
import { useIntegrationsData } from "./load";

function LiveIntegrations() {
  const loaded = useIntegrationsData();
  if (!loaded) return null;
  return (
    <IntegrationsList
      key="live"
      initial={{
        workspace: loaded.workspace,
        connectors: loaded.connectors,
        personal: loaded.personal,
      }}
      isAdmin={loaded.role === "admin"}
    />
  );
}

export default function IntegrationsPage() {
  return (
    <Suspense fallback={null}>
      <LiveIntegrations />
    </Suspense>
  );
}
