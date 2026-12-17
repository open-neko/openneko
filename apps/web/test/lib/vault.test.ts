import { describe, expect, it } from "vitest";
import { vaultKind, vaultLabel, vaultMatches, type VaultItem } from "@/lib/vault";

const item = (login: string, labels: string[] = []): VaultItem => ({
  id: "1",
  site: "shop.example",
  login,
  createdAt: "2026-12-17T10:00:00Z",
  fields: labels.map((label) => ({ name: label.toLowerCase(), label, secret: true })),
});

describe("vaultKind", () => {
  it("names an item with no fields a login", () => {
    expect(vaultKind(item("amy"))).toBe("login");
  });
  it("names an item with a card field a card", () => {
    expect(vaultKind(item("Company Visa", ["Card number", "CVC"]))).toBe("card");
    expect(vaultKind(item("Company Card", ["Number"]))).toBe("card");
  });
  it("names each other item with fields other", () => {
    expect(vaultKind(item("Portal key", ["API key"]))).toBe("other");
  });
});

describe("vaultMatches", () => {
  it("finds an item by site, name or field label", () => {
    expect(vaultMatches(item("amy"), "SHOP")).toBe(true);
    expect(vaultMatches(item("amy"), "am")).toBe(true);
    expect(vaultMatches(item("Portal key", ["API key"]), "api")).toBe(true);
    expect(vaultMatches(item("amy"), "bank")).toBe(false);
  });
});

describe("vaultLabel", () => {
  it("starts a label with a capital", () => {
    expect(vaultLabel("expiry date")).toBe("Expiry date");
    expect(vaultLabel("CVC")).toBe("CVC");
  });
});
