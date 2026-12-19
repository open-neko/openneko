import type { PackUserConnectionStatus } from "@neko/llm/graphjin/pack-user-connections";

/** A personal account connection that a pack of the catalog declares. The server reads it from the packs. */
export type PackConnector = {
  packId: string;
  key: string;
  label: string;
  description: string;
  needs: string;
};

/** The connectors that the person cannot connect yet, because no installed pack offers them. */
export function connectorsToSetUp(available: PackConnector[], personal: Pick<PackUserConnectionStatus, "packId" | "key">[]): PackConnector[] {
  return available.filter((connector) => !personal.some((row) => row.packId === connector.packId && row.key === connector.key));
}
