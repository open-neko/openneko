"use client";

import { createContext, useContext } from "react";

const YouContext = createContext<string>("");

/** The name of the signed-in person, for the chat screens. */
export function ChatYouProvider({ name, children }: { name: string; children: React.ReactNode }) {
  return <YouContext.Provider value={name}>{children}</YouContext.Provider>;
}

export function useChatYou(): string {
  return useContext(YouContext);
}
