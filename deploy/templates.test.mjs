import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, readdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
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

const enclosingBraces = (text, at) => {
  let depth = 0;
  let start = at;
  for (; start >= 0; start--) {
    if (text[start] === "}") depth++;
    if (text[start] === "{" && depth-- === 0) break;
  }
  depth = 0;
  for (let end = start; end < text.length; end++) {
    if (text[end] === "{") depth++;
    if (text[end] === "}" && --depth === 0) return text.slice(start, end + 1);
  }
  return text.slice(start);
};

const imageBlock = (text, nameLine) => {
  for (const m of text.matchAll(nameLine)) {
    const block = enclosingBraces(text, m.index + 1);
    if (/\bimage\s*[:=]/.test(block)) return block;
  }
  return null;
};

const definitions = {
  gcp: (text) => {
    const out = {};
    for (const block of text.matchAll(/^locals \{\n([\s\S]*?)^\}/gm)) {
      for (const m of block[1].matchAll(/^  (\w+)\s*=([\s\S]*?)(?=^  \w+\s*=|$(?![\s\S]))/gm)) out[`local.${m[1]}`] = m[2];
    }
    return out;
  },
  azure: (text) => {
    const out = {};
    for (const m of text.matchAll(/^var (\w+) = ([[{])/gm)) {
      const open = m[2];
      const close = open === "[" ? "]" : "}";
      let depth = 0;
      for (let i = m.index + m[0].length - 1; i < text.length; i++) {
        if (text[i] === open) depth++;
        if (text[i] === close && --depth === 0) {
          out[m[1]] = text.slice(m.index, i + 1);
          break;
        }
      }
    }
    return out;
  },
};

const resolve = (region, defs) => {
  let text = region;
  const seen = new Set();
  for (let grew = true; grew; ) {
    grew = false;
    for (const [name, body] of Object.entries(defs)) {
      if (seen.has(name) || !new RegExp(`(^|[^\\w.])${name.replace(".", "\\.")}\\b`).test(text)) continue;
      seen.add(name);
      text += "\n" + body;
      grew = true;
    }
  }
  return text;
};

const containerOf = {
  gcp: (role) => {
    const block = imageBlock(templates.gcp, new RegExp(`\\n\\s+name\\s+=\\s+"${role}"\\n`, "g"));
    return block && resolve(block, definitions.gcp(templates.gcp));
  },
  aws: (role) => {
    const lines = templates.aws.split("\n");
    const start = lines.findIndex((l) => l === `        - Name: ${role}`);
    if (start < 0) return null;
    const end = lines.findIndex((l, i) => i > start && (/^        - /.test(l) || /^  \S/.test(l) || /^      \S/.test(l)));
    return lines.slice(start, end < 0 ? undefined : end).join("\n");
  },
  azure: (role) => {
    const block = imageBlock(templates.azure, new RegExp(`\\n\\s+name: '${role}'\\n`, "g"));
    return block && resolve(block, definitions.azure(read("azure", "main.bicep")));
  },
};

const webList = requiredNames(mustSet["All platforms"].split("\n- ").find((item) => item.startsWith("Web:")) ?? "");

const roleRules = {
  web: { must: [...webList], never: [] },
  runner: {
    must: ["OPENNEKO_RUNNER_SECRET", "OPENNEKO_AGENT_RUNS_DIR"],
    never: ["NEKO_PG_PASSWORD", "NEKO_PG_HOST", "OPENNEKO_SECRET_KEY", "OPENNEKO_DATA_SECRET", "OPENNEKO_JOBS_WAKE_TOKEN", "OPENNEKO_SETUP_KEY", "OPENNEKO_STATE_BUCKET_SECRET", "OPENNEKO_FILES_BUCKET_SECRET"],
  },
  serve: {
    must: ["OPENNEKO_SERVE_CREDENTIALS", "OPENNEKO_SERVE_ADDR", "OPENNEKO_GRAPHJIN_CONFIG", "OPENNEKO_GRAPHJIN_ADDR", "OPENNEKO_FILES_BUCKET"],
    never: ["NEKO_PG_PASSWORD", "OPENNEKO_SECRET_KEY", "OPENNEKO_JOBS_WAKE_TOKEN", "OPENNEKO_SETUP_KEY", "OPENNEKO_RUNNER_SECRET"],
  },
};

test("SERVERLESS.md lists the web variables for all platforms", () => {
  assert.ok(webList.size >= 8, `found only ${[...webList]}`);
});

for (const platform of Object.keys(templates)) {
  for (const [role, rule] of Object.entries(roleRules)) {
    test(`the ${platform} ${role} container gets its own variables and no other secret`, () => {
      const text = containerOf[platform](role);
      assert.ok(text, `no ${role} container in the ${platform} template`);
      assert.deepEqual(rule.must.filter((name) => !has(text, name)), [], "missing");
      assert.deepEqual(rule.never.filter((name) => has(text, name)), [], "must not be set");
    });
  }
}

const bicep = process.env.BICEP ?? "bicep";
const bicepWorks = spawnSync(bicep, ["--version"]).status === 0;

test("mainTemplate.json is the build of main.bicep", { skip: !bicepWorks && "no bicep binary; set BICEP" }, () => {
  const dir = mkdtempSync(join(tmpdir(), "bicep-"));
  try {
    const out = join(dir, "main.json");
    const run = spawnSync(bicep, ["build", join(here, "azure", "main.bicep"), "--outfile", out], { encoding: "utf8" });
    assert.equal(run.status, 0, run.stderr);
    const strip = (doc) => {
      delete doc.metadata?._generator;
      return JSON.stringify(doc, (key, value) => (key === "templateHash" ? undefined : value));
    };
    assert.equal(strip(JSON.parse(read("azure", "mainTemplate.json"))), strip(JSON.parse(readFileSync(out, "utf8"))), "run bicep build main.bicep --outfile mainTemplate.json");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

const setupKeySteps = {
  gcp: { readme: read("gcp", "cloud-run", "README.md"), output: read("gcp", "cloud-run", "outputs.tf"), command: "setup_key_command" },
  aws: { readme: read("aws", "README.md"), output: read("aws", "openneko.yaml"), command: "SetupKeyCommand" },
  azure: { readme: read("azure", "README.md"), output: read("azure", "main.bicep"), command: "setupKeyCommand" },
};

for (const [platform, { readme, output, command }] of Object.entries(setupKeySteps)) {
  test(`the ${platform} template makes a setup key and says where to read it`, () => {
    assert.match(output, new RegExp(`\\b${command}\\b`), "no output prints the setup key");
    const after = readme.split(/^## After the install$/m)[1]?.split(/^## /m)[0] ?? "";
    assert.match(after, new RegExp(command), "the steps do not name the setup key output");
    assert.match(after, /Enter the setup key/);
    assert.match(after, /sign-in/);
    assert.doesNotMatch(after, /Create the administrator/);
  });
}
