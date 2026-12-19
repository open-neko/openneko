import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

const search = { value: "returnTo=%2Fadmin%2Fsettings&error=wrong" };

vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(search.value),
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
    expect(html).toContain("Enter the setup key from the place where you installed OpenNeko");
    expect(html).not.toContain("cloud console");
    expect(html).toContain("That setup key is not correct.");
  });

  it("shows a fixed message for a code, and never the text of the address", () => {
    search.value = "error=Call+555-0100+to+get+your+key";
    const html = renderToStaticMarkup(createElement(SetupKeyPage));
    expect(html).not.toContain("555-0100");
    expect(html).not.toContain('role="alert"');
  });
});
