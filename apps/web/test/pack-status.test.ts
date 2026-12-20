import { expect, it } from "vitest";
import { packHeader } from "@/lib/pack-status";

const cannot = "OpenNeko cannot connect to the store database. Check the login in the pack settings.";

it("says at once that OpenNeko cannot connect, not that the pack is installed", () => {
  expect(packHeader({ status: "installed", version: "0.4.11", sourceUnreachable: cannot })).toEqual({ badge: "Cannot connect", tone: "danger", unreachable: cannot });
});

it("shows an installed pack whose connection answers as installed", () => {
  expect(packHeader({ status: "installed", version: "0.4.11" })).toEqual({ badge: "Installed", tone: "success" });
});

it("takes the reason of a review", () => {
  expect(packHeader({ status: "installed", version: "0.4.11" }, cannot).unreachable).toBe(cannot);
});

it("shows a failed or missing install", () => {
  expect(packHeader({ status: "failed", version: "0.4.11" }).badge).toBe("Install failed");
  expect(packHeader(null).badge).toBe("Not installed");
});
