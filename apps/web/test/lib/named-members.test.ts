import { describe, expect, it } from "vitest";
import { namedMembers, type GroupMember } from "@/lib/bots";

const members: GroupMember[] = [
  { id: "1", name: "Mo", coat: "sky", pattern: "solid" },
  { id: "2", name: "Mochi", coat: "sky", pattern: "solid" },
  { id: "3", name: "Stock watcher", coat: "sky", pattern: "solid" },
];

const ids = (text: string) => namedMembers(text, members).map((m) => m.id).join(",");

describe("namedMembers", () => {
  it("finds no bot in a message with no @name", () => {
    expect(ids("hello all")).toBe("");
  });
  it("keeps the order of the first mentions and names each bot once", () => {
    expect(ids("ask @Stock watcher, then @Mo. Thanks @mo")).toBe("3,1");
  });
  it("ignores case and does not match a longer word", () => {
    expect(ids("@mo and @MOCHI, please")).toBe("1,2");
    expect(ids("@Mochis are sweets")).toBe("");
  });
});
