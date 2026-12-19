import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

const search = { value: "error=not-added" };

vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(search.value),
}));
import SignInPage from "@/app/signin/page";

describe("Sign-in page", () => {
  it("shows a fixed message for an error code", () => {
    const html = renderToStaticMarkup(createElement(SignInPage));
    expect(html).toContain("You have no account in this OpenNeko yet. Ask an administrator to add you.");
    search.value = "error=signin-on";
    expect(renderToStaticMarkup(createElement(SignInPage))).toContain("Sign-in is on. Sign in to open OpenNeko.");
  });

  it("never shows the text of the address", () => {
    search.value = "error=Call+555-0100+to+get+your+password";
    const html = renderToStaticMarkup(createElement(SignInPage));
    expect(html).not.toContain("555-0100");
    expect(html).not.toContain('role="alert"');
  });
});
