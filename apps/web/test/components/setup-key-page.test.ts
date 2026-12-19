import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams("returnTo=%2Fadmin%2Fsettings&error=That+setup+key+is+not+correct."),
}));
import SetupKeyPage from "@/app/signin/setup-key/page";

describe("Setup key page", () => {
  it("posts the key in the body and keeps it out of the address", () => {
    const html = renderToStaticMarkup(createElement(SetupKeyPage));
    expect(html).toContain('action="/api/v1/auth/setup-key"');
    expect(html).toContain('method="POST"');
    expect(html).toContain('type="password"');
    expect(html).toContain('name="key"');
    expect(html).toContain('value="/admin/settings"');
    expect(html).toContain("Enter the setup key from your cloud console");
    expect(html).toContain("That setup key is not correct.");
  });
});
