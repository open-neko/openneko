import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { SetupKeyNotice } from "@/app/admin/settings/signin/SetupKeyNotice";

describe("SetupKeyNotice", () => {
  it("says in business words that the setup key still opens the install", () => {
    const html = renderToStaticMarkup(createElement(SetupKeyNotice));
    expect(html).toContain("The setup key still opens this install. It stops when an administrator signs in.");
    expect(html).toContain('data-slot="alert"');
  });
});
