import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const read = (...parts) => readFileSync(join(here, ...parts), "utf8");
const serverless = readFileSync(join(here, "..", "SERVERLESS.md"), "utf8");

const templates = {
  gcp: readdirSync(join(here, "gcp", "cloud-run"))
    .filter((f) => f.endsWith(".tf"))
    .map((f) => read("gcp", "cloud-run", f))
    .join("\n"),
  aws: read("aws", "openneko.yaml"),
  azure: [read("azure", "main.bicep"), ...readdirSync(join(here, "azure", "modules")).map((f) => read("azure", "modules", f))].join("\n"),
};

const sectionsOf = (text, level) => {
  const head = "#".repeat(level) + " ";
  const out = {};
  let name = null;
  for (const line of text.split("\n")) {
    if (line.startsWith(head)) {
      name = line.slice(head.length).trim();
      out[name] = "";
    } else if (name !== null && /^#{1,6} /.test(line) && line.match(/^#+/)[0].length < level) {
      name = null;
    } else if (name !== null) {
      out[name] += line + "\n";
    }
  }
  return out;
};

const variableName = /\b(?:OPENNEKO|NEKO)_[A-Z0-9_]*[A-Z0-9]\b/g;

const requiredNames = (text) => {
  const names = new Set();
  for (const m of text.matchAll(/(no\s+)?`([^`]+)`/g)) {
    if (m[1]) continue;
    for (const name of m[2].matchAll(variableName)) names.add(name[0]);
  }
  return names;
};

const mustSet = sectionsOf(sectionsOf(serverless, 2)["What a deploy template must set"] ?? "", 3);

const platformSections = {
  gcp: ["All platforms", "Google Cloud Run (one copy)"],
  aws: ["All platforms", "AWS ECS on Fargate"],
  azure: ["All platforms", "AWS ECS on Fargate", "Azure Container Apps"],
};

const has = (text, name) => new RegExp(`\\b${name}\\b`).test(text);

test("SERVERLESS.md names the template sections", () => {
  for (const sections of Object.values(platformSections)) {
    for (const section of sections) {
      assert.ok(mustSet[section] !== undefined, `SERVERLESS.md has no section "${section}" under "What a deploy template must set"`);
      assert.ok(requiredNames(mustSet[section]).size > 0, `the section "${section}" names no variable`);
    }
  }
});

for (const [platform, sections] of Object.entries(platformSections)) {
  test(`the ${platform} template sets each variable that SERVERLESS.md requires`, () => {
    const missing = [];
    for (const section of sections) {
      for (const name of requiredNames(mustSet[section] ?? "")) {
        if (!has(templates[platform], name)) missing.push(`${name} (${section})`);
      }
    }
    assert.deepEqual(missing, []);
  });

  test(`the ${platform} template sets no variable that SERVERLESS.md does not name`, () => {
    const documented = new Set(serverless.match(variableName));
    const unknown = [...new Set(templates[platform].match(variableName))].filter((name) => !documented.has(name));
    assert.deepEqual(unknown, []);
  });

  test(`the ${platform} template names its install kind`, () => {
    assert.ok(has(templates[platform], "OPENNEKO_INSTALL_KIND"));
    assert.ok(templates[platform].includes(`${platform}-marketplace`));
  });
}

test("the templates run the same release by default", () => {
  const tags = {
    gcp: templates.gcp.match(/variable "image_tag"[\s\S]*?default\s*=\s*"([^"]+)"/)?.[1],
    aws: templates.aws.match(/ImageTag:\s*\n\s*Type: String\s*\n\s*Default: (\S+)/)?.[1],
    azure: templates.azure.match(/param imageTag string = '([^']+)'/)?.[1],
    azureUi: JSON.parse(read("azure", "createUiDefinition.json")).parameters.basics.find((b) => b.name === "imageTag")?.defaultValue,
    azureBuilt: JSON.parse(read("azure", "mainTemplate.json")).parameters.imageTag?.defaultValue,
  };
  assert.ok(tags.gcp, "no default image tag in the gcp template");
  for (const [where, tag] of Object.entries(tags)) assert.equal(tag, tags.gcp, `${where} runs ${tag}`);
});

test("the Azure form gives each template parameter that has no default", () => {
  const built = JSON.parse(read("azure", "mainTemplate.json"));
  const ui = JSON.parse(read("azure", "createUiDefinition.json"));
  const outputs = Object.keys(ui.parameters.outputs);
  for (const name of outputs) assert.ok(built.parameters[name], `the form gives ${name}, which the template does not take`);
  for (const [name, p] of Object.entries(built.parameters)) {
    if (p.defaultValue === undefined) assert.ok(outputs.includes(name), `the form does not give ${name}`);
  }
});
