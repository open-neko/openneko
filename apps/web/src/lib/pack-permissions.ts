const permissionTitles: Record<string, string> = {
  customerPii: "Reads customer personal details",
  paymentData: "Reads payment details",
  apiWrite: "Changes it can ask to make",
  database: "Reads the database",
  network: "Connects to addresses outside this computer",
  oauth: "Connects accounts",
  moneyCounted: "Amounts that the money limits count",
  noMoney: "Details that carry no money",
};

const permissionOrder = Object.keys(permissionTitles);

export function readableWords(value: string): string {
  const words = value.replaceAll(/([a-z0-9])([A-Z])/g, "$1 $2").replaceAll(/[._-]+/g, " ").trim().toLowerCase();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

export function fieldLabel(field: { key: string; label?: string }): string {
  return field.label?.trim() || readableWords(field.key);
}

export function choiceLabel(input: { valueLabels?: Record<string, string> }, value: string | number | boolean): string {
  return input.valueLabels?.[String(value)]?.trim() || readableWords(String(value));
}

export function permissionLines(permissions: Record<string, string>): Array<{ key: string; title: string; text: string }> {
  const rank = (key: string) => { const i = permissionOrder.indexOf(key); return i < 0 ? permissionOrder.length : i; };
  return Object.entries(permissions)
    .sort(([a], [b]) => rank(a) - rank(b) || a.localeCompare(b))
    .map(([key, value]) => ({ key, title: permissionTitles[key] ?? readableWords(key), text: value }));
}
