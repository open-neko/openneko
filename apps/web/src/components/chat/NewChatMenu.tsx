"use client";

import { useRouter } from "next/navigation";
import { Plus, UserPlus, Users } from "lucide-react";
import { MenuItem, OverflowMenu } from "@/components/ui/overflow-menu";

export function NewChatMenu() {
  const router = useRouter();
  return (
    <OverflowMenu size="icon" label="New chat" icon={<Plus aria-hidden="true" strokeWidth={2} />}>
      <MenuItem onSelect={() => router.push("/chat/bots/new")}>
        <UserPlus aria-hidden="true" strokeWidth={1.9} />
        New bot
      </MenuItem>
      <MenuItem onSelect={() => router.push("/chat/groups/new")}>
        <Users aria-hidden="true" strokeWidth={1.9} />
        New group
      </MenuItem>
    </OverflowMenu>
  );
}
