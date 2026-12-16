"use client";

import { useRouter } from "next/navigation";
import { Plus } from "lucide-react";
import { MenuItem, OverflowMenu } from "@/components/ui/overflow-menu";

export function NewChatMenu() {
  const router = useRouter();
  return (
    <OverflowMenu size="icon" label="New chat" icon={<Plus aria-hidden="true" strokeWidth={2} />}>
      <MenuItem onSelect={() => router.push("/chat/bots/new")}>New bot</MenuItem>
      <MenuItem onSelect={() => router.push("/chat/groups/new")}>New group</MenuItem>
    </OverflowMenu>
  );
}
