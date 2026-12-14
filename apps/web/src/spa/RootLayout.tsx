import { Outlet, ScrollRestoration, useRouteLoaderData } from "react-router";
import { DensityProvider } from "@/components/DensityProvider";
import AppRail, { type RailIdentity } from "@/components/AppRail";
import CommandDock from "@/components/CommandDock";
import CompanyPages from "@/components/CompanyPages";
import AppToaster from "@/components/AppToaster";
import OfflineBanner from "./OfflineBanner";

export function useIdentity(): RailIdentity | undefined {
  return useRouteLoaderData("root") as RailIdentity | undefined;
}

export default function RootLayout() {
  const identity = useIdentity();
  return (
    <>
      <a href="#main-content" className="skip-to-main">
        Skip to main content
      </a>
      <DensityProvider>
        <AppRail initial={identity} />
        <div id="main-content">
          <OfflineBanner />
          <CompanyPages isAdmin={identity?.mode !== "member"} />
          <Outlet />
        </div>
        <CommandDock />
      </DensityProvider>
      <AppToaster />
      <ScrollRestoration />
    </>
  );
}
