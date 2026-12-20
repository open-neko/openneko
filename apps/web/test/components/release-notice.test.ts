import { describe, expect, it } from "vitest";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { ReleaseNoticeCard, type ReleaseNoticeData } from "@/app/admin/settings/ReleaseNotice";
import { DiagnosisPanel } from "@/app/admin/settings/diagnosis/page";

const notice: ReleaseNoticeData = {
  checkOn: true,
  current: "7.3.2",
  update: {
    version: "7.4.0",
    summary: ["Bug Fixes", "• Name people and sources", "<b>not markup</b>"],
    security: false,
    databaseChanges: false,
  },
  install: { kind: "laptop", label: "Install on a computer", steps: ["Run openneko upgrade."] },
};

function render(data: ReleaseNoticeData) {
  return renderToStaticMarkup(createElement(ReleaseNoticeCard, { notice: data, onDismiss: () => {} }));
}

describe("ReleaseNoticeCard", () => {
  it("names the new and the running version and the steps of this install", () => {
    const html = render(notice);
    expect(html).toContain("OpenNeko 7.4.0 is ready. You run 7.3.2.");
    expect(html).toContain("OpenNeko does not update by itself.");
    expect(html).toContain("How to update: Install on a computer");
    expect(html).toContain("Run openneko upgrade.");
    expect(html).toContain("Update ready");
    expect(html).toContain("Hide until the next version");
    expect(html).not.toContain("changes the database");
  });

  it("shows the release text as text, never as markup", () => {
    const html = render(notice);
    expect(html).toContain("&lt;b&gt;not markup&lt;/b&gt;");
    expect(html).not.toContain("<b>not markup</b>");
  });

  it("marks a security release as important and warns about database changes", () => {
    const html = render({ ...notice, update: { ...notice.update!, security: true, databaseChanges: true } });
    expect(html).toContain("Important: security fix");
    expect(html).toContain("This update changes the database. Make a backup before you update.");
  });

  it("shows nothing when no update is ready", () => {
    expect(render({ ...notice, update: null })).toBe("");
  });
});

describe("DiagnosisPanel", () => {
  it("says what the report holds and what OpenNeko removes before it exists", () => {
    const html = renderToStaticMarkup(
      createElement(DiagnosisPanel, { create: async () => ({ report: "", fileName: "x.txt" }) }),
    );
    expect(html).toContain("OpenNeko removes secrets and customer data that it finds.");
    expect(html).not.toContain("never holds");
    expect(html).toContain("Create a diagnosis report");
    expect(html).toContain("The passwords, keys, tokens and connection addresses that it finds");
    expect(html).toContain("No report yet. Create one to see it here.");
    expect(html).not.toContain("Download the report");
  });
});
