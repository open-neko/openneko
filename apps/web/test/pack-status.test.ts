import { expect, it } from "vitest";
import { packHeader, packUpdateLabel, packVersion } from "@/lib/pack-status";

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

it("shows the installed version and a newer bundled one as an update", () => {
  expect(packVersion({ status: "installed", version: "0.4.11", availableVersion: "0.4.12" }, "0.4.12")).toEqual({ version: "0.4.11", update: "Version 0.4.12 is available." });
  expect(packVersion({ status: "installed", version: "0.4.12" }, "0.4.12")).toEqual({ version: "0.4.12" });
  expect(packVersion(null, "0.4.12")).toEqual({ version: "0.4.12" });
});

it("shows one current reason: a failed connection hides an older failure", () => {
  const older = "DeepORG did not list its tables, so the pack cannot check its table names; try again.";
  expect(packHeader({ status: "installed", version: "0.4.11", lastError: older, sourceUnreachable: cannot })).toEqual({ badge: "Cannot connect", tone: "danger", unreachable: cannot });
  expect(packHeader({ status: "installed", version: "0.4.11", lastError: older }, cannot).lastError).toBeUndefined();
  expect(packHeader({ status: "installed", version: "0.4.11", lastError: older }).lastError).toBe(older);
  expect(packHeader({ status: "installed", version: "0.4.11", lastError: null }).lastError).toBeUndefined();
});

it("offers an update only when a newer version exists", () => {
  expect(packUpdateLabel({ status: "installed", version: "0.4.11", availableVersion: "0.4.13" }, "configure")).toBe("Review available update");
  expect(packUpdateLabel({ status: "installed", version: "0.4.13" }, "configure")).toBeUndefined();
  expect(packUpdateLabel({ status: "installed", version: "0.4.11", availableVersion: "0.4.13" }, "upgrade")).toBe("Edit installed version");
});
