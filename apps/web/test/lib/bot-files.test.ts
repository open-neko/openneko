import { describe, expect, it } from "vitest";
import { fileSizeLabel, groupBotFiles, type BotFile } from "@/lib/bot-files";

const now = Date.parse("2026-12-17T12:00:00Z");
const file = (name: string, kind: BotFile["kind"], at: string): BotFile => ({
  name,
  href: `/api/v1/work/files/${name}`,
  kind,
  from: "bot",
  sizeBytes: 10,
  at,
});
const files = [
  file("order-7.jpg", "media", "2026-12-16T09:00:00Z"),
  file("Report.xlsx", "file", "2026-12-15T09:00:00Z"),
  file("old-report.pdf", "file", "2026-11-01T09:00:00Z"),
];

describe("groupBotFiles", () => {
  it("puts the files of the last seven days first", () => {
    const { recent, older } = groupBotFiles(files, "all", "", now);
    expect(recent.map((f) => f.name)).toEqual(["order-7.jpg", "Report.xlsx"]);
    expect(older.map((f) => f.name)).toEqual(["old-report.pdf"]);
  });

  it("keeps one kind and matches the search text in any case", () => {
    expect(groupBotFiles(files, "media", "", now).recent.map((f) => f.name)).toEqual(["order-7.jpg"]);
    const found = groupBotFiles(files, "file", " report ", now);
    expect([...found.recent, ...found.older].map((f) => f.name)).toEqual(["Report.xlsx", "old-report.pdf"]);
  });
});

describe("fileSizeLabel", () => {
  it("uses the unit that fits", () => {
    expect([fileSizeLabel(512), fileSizeLabel(82 * 1024), fileSizeLabel(3 * 1024 * 1024)]).toEqual(["512 B", "82 KB", "3.0 MB"]);
  });
});
