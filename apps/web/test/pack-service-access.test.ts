import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { CreateAccessKeyForm, type Right } from "../src/components/admin/PackServiceAccess";

const offered: Right[] = ["runWorkflows", "postMessages", "actForPeople", "sendEvents"];

it("starts a new access key with no right chosen and the create button off", () => {
  const html = renderToStaticMarkup(createElement(CreateAccessKeyForm, {
    packId: "shop",
    offered,
    people: [],
    busy: false,
    creating: false,
    onCreate: async () => true,
  }));
  expect(html.match(/role="checkbox"/g)).toHaveLength(4);
  expect(html).not.toContain('aria-checked="true"');
  expect(html).toContain("Choose at least one thing that the service may do.");
  const button = html.match(/<button[^>]*type="submit"[^>]*>/)?.[0] ?? "";
  expect(button).toContain("disabled");
  expect(button).toContain('aria-describedby="access-rights-hint-shop"');
  expect(html).not.toContain("People this service may act for");
});
