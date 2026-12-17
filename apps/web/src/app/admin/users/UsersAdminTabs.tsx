"use client";

import { useRouter } from "next/navigation";
import type { DeviceRow, IdpGroupRow, UserGroupRow } from "@neko/db";
import { Tab, Tabs } from "@/components/ui/tabs";
import { DevicesPanel } from "./DevicesPanel";
import { GroupsPanel } from "./GroupsPanel";
import { IdpRulesPanel, type IdpRuleView } from "./IdpRulesPanel";
import { UsersClient, type AdminUserRow } from "./UsersClient";
import { Card } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";

export type UsersAdminTab = "users" | "groups" | "idp-rules" | "devices";

export function UsersAdminTabs({
  tab,
  users,
  identitySetup,
  groups,
  idpGroups,
  rules,
  devices,
  signInProvider,
  directoryProvider,
  directoryCreateLabel,
}: {
  tab: UsersAdminTab;
  users: AdminUserRow[];
  identitySetup: boolean;
  groups: UserGroupRow[];
  idpGroups: IdpGroupRow[];
  rules: IdpRuleView[];
  devices: DeviceRow[];
  signInProvider: string | null;
  directoryProvider: string | null;
  directoryCreateLabel: string | null;
}) {
  const router = useRouter();
  const select = (next: UsersAdminTab) => router.replace(next === "users" ? "/admin/users" : `/admin/users?tab=${next}`, { scroll: false });

  return (
    <Card as="section" className="settings-card">
      {!identitySetup && (
        <Tabs aria-label="User administration" className="mb-5">
          <Tab selected={tab === "users"} onClick={() => select("users")}>People</Tab>
          <Tab selected={tab === "groups"} onClick={() => select("groups")}>Groups</Tab>
          <Tab selected={tab === "idp-rules"} onClick={() => select("idp-rules")}>IdP rules</Tab>
          <Tab selected={tab === "devices"} onClick={() => select("devices")}>Devices</Tab>
        </Tabs>
      )}
      {tab === "users" && (
        <>
          <div className="settings-card-head">
            <div>
              <h2 className="settings-card-title">{identitySetup ? "Your admin email" : "Users"}</h2>
              <p className="settings-card-copy">
                {identitySetup
                  ? "Your local account is ready to use. Add your email before you turn on SSO; your work stays with this account."
                  : signInProvider
                    ? "Add users before their first sign-in, choose administrators, and disable accounts. Group membership decides which items each user holds."
                    : "This installation runs as a single operator until you set up sign-in."}
              </p>
            </div>
            <div className="settings-source">
              <Badge variant="muted">{users.length} total</Badge>
            </div>
          </div>
          <UsersClient
            users={users}
            identitySetup={identitySetup}
            signInProvider={signInProvider}
            directoryCreateLabel={directoryCreateLabel}
          />
        </>
      )}
      {tab === "groups" && <GroupsPanel groups={groups} />}
      {tab === "devices" && <DevicesPanel devices={devices} />}
      {tab === "idp-rules" && (
        <IdpRulesPanel groups={groups} idpGroups={idpGroups} rules={rules} directoryProvider={directoryProvider} />
      )}
    </Card>
  );
}
