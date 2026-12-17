export type VaultField = { name: string; label: string; secret: boolean };
export type VaultItem = { id: string; site: string; login: string; createdAt: string; fields?: VaultField[] };
export type VaultKind = "login" | "card" | "other";

const CARD_WORDS = /\b(card|cvc|cvv|expiry|expires)\b/i;

/** A site login has no named fields. An item with a card field is a card. */
export function vaultKind(item: VaultItem): VaultKind {
  const fields = item.fields ?? [];
  if (fields.length === 0) return "login";
  return CARD_WORDS.test(item.login) || fields.some((field) => CARD_WORDS.test(field.label)) ? "card" : "other";
}

export function vaultMatches(item: VaultItem, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return [item.site, item.login, ...(item.fields ?? []).map((field) => field.label)].some((text) => text.toLowerCase().includes(q));
}

/** A field label as a person reads it: the first letter is a capital. */
export function vaultLabel(label: string): string {
  return label ? label[0].toUpperCase() + label.slice(1) : label;
}
