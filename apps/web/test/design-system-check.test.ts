import { describe, expect, it } from "vitest";
import {
  compareToBaseline,
  countViolations,
  inspectCss,
  inspectTsx,
} from "../../../scripts/check-web-design-system.mjs";

const page = "apps/web/src/app/example/page.tsx";
const css = "apps/web/src/app/styles/_example.css";
const rules = (violations: { rule: string }[]) => violations.map((violation) => violation.rule);

describe("web design-system check", () => {
  it("finds a menu item with no icon or a one-word action", () => {
    const source = `
      <MenuItem onSelect={() => go()}>New bot</MenuItem>
      <MenuItem onSelect={() => go()}><Trash2 aria-hidden="true" />Delete</MenuItem>
      <MenuItem onSelect={() => go()}><Trash2 aria-hidden="true" strokeWidth={1.9} />Delete group</MenuItem>`;
    expect(rules(inspectTsx(page, source))).toEqual(["menu-item-icon", "menu-item-icon"]);
  });

  it("finds hand-made boxes, browser dialogs, raw elements and clickable divs", () => {
    const source = `
      <div className="rounded-control bg-danger-soft px-3 py-2 text-danger">Failed</div>
      <span className="rounded-full bg-success-soft px-1.5 py-px">ok</span>
      if (window.confirm("Remove?")) {}
      <label htmlFor="x">Name</label>
      <div onClick={() => open()}>Open</div>`;
    expect(rules(inspectTsx(page, source)).sort()).toEqual(
      ["alert-box", "browser-dialog", "clickable-element", "raw-element"].sort(),
    );
  });

  it("finds title= on elements but not on component props", () => {
    const source = `
      <IconButton label="Close" title="Close the panel" onClick={() => close()} />
      <span title={name}>{name}</span>
      <Disclosure title="Details">x</Disclosure>
      <iframe title="Preview" />`;
    expect(rules(inspectTsx(page, source))).toEqual(["title-tooltip", "title-tooltip"]);
  });

  it("finds fixed sizes in inline styles and accepts tokens and dynamic values", () => {
    const source = `
      <div style={{ minWidth: 920 }} />
      <div style={{ fontSize: "var(--type-label)" }} />
      <div style={{ height: h }} />`;
    expect(rules(inspectTsx(page, source))).toEqual(["inline-style"]);
  });

  it("finds raw CSS values and accepts tokens", () => {
    const source = `
      .a { border-radius: 8px; box-shadow: 0 1px 2px rgba(0,0,0,.1); font-size: 13px; font-weight: 650; }
      .b { border-radius: var(--radius); box-shadow: var(--shadow-lift); font-size: var(--type-body); font-weight: var(--weight-bold); }
      .c { border-radius: 50%; box-shadow: none; }
      .d { border-radius: var(--radius-lg) var(--radius-lg) 0 0; box-shadow: var(--ring-focus), var(--shadow-lift); }`;
    const found = rules(inspectCss(css, source));
    expect(found.filter((rule) => rule === "css-raw-value")).toHaveLength(4);
    expect(found.filter((rule) => rule === "css-raw-color")).toHaveLength(1);
  });

  it("finds a hand-made card rule", () => {
    const source = `.box { border: 1px solid var(--border); border-radius: var(--radius); background: var(--card); }`;
    expect(rules(inspectCss(css, source))).toEqual(["css-hand-card"]);
  });

  it("does not count a rule that removes the border", () => {
    const source = `.a { border: 0; border-radius: var(--radius); background: transparent; }
      .b { border: none; border-radius: 0; background: var(--card) }`;
    expect(rules(inspectCss(css, source))).toEqual([]);
  });

  it("leaves the token file alone", () => {
    expect(inspectCss("apps/web/src/app/styles/_tokens.css", ".a { color: rgb(0 0 0); }")).toEqual([]);
  });

  it("fails only when a count goes up", () => {
    const counts = countViolations([
      { file: "a.tsx", rule: "alert-box" },
      { file: "a.tsx", rule: "alert-box" },
      { file: "b.tsx", rule: "raw-element" },
    ]);
    const baseline = { "a.tsx": { "alert-box": 1 }, "b.tsx": { "raw-element": 3 } };
    const { increases, decreases } = compareToBaseline(counts, baseline, ["a.tsx", "b.tsx"]);
    expect(increases).toEqual([{ file: "a.tsx", rule: "alert-box", now: 2, allowed: 1 }]);
    expect(decreases).toEqual([{ file: "b.tsx", rule: "raw-element", now: 1, allowed: 3 }]);
  });
});
