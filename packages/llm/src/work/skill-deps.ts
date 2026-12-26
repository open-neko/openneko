// What the bundled skills in packages/llm/assets/builtin-skills and
// recipes/sandbox/skills need. Keep recipes/sandbox/Dockerfile,
// recipes/sandbox/skills/package.json and scripts/skill-doctor.ts in step.

export interface SkillDeps {
  python: string[];
  pip: string[];
  node?: string[];
  npm?: string[];
  binaries: string[];
  apt: string[];
  brew: string[];
}

export const KNOWN_SKILL_DEPS: Record<string, SkillDeps> = {
  "skill-creator": {
    python: ["yaml"],
    pip: ["PyYAML"],
    binaries: [],
    apt: [],
    brew: [],
  },
  docx: {
    python: [],
    pip: [],
    node: ["fflate", "fast-xml-parser"],
    npm: ["fflate@0.8.3", "fast-xml-parser@5.12.0"],
    binaries: ["node"],
    apt: [],
    brew: ["node"],
  },
  pdf: {
    python: [],
    pip: [],
    node: ["pdf-lib", "@pdf-lib/fontkit", "pdfjs-dist"],
    npm: ["pdf-lib@1.17.1", "@pdf-lib/fontkit@1.1.1", "pdfjs-dist@6.5.438"],
    binaries: ["node", "pdftoppm", "tesseract"],
    apt: ["poppler-utils", "tesseract-ocr"],
    brew: ["node", "poppler", "tesseract"],
  },
  pptx: {
    python: [],
    pip: [],
    node: ["fflate", "fast-xml-parser"],
    npm: ["fflate@0.8.3", "fast-xml-parser@5.12.0"],
    binaries: ["node"],
    apt: [],
    brew: ["node"],
  },
  xlsx: {
    python: [],
    pip: [],
    node: ["fflate", "fast-xml-parser", "fast-formula-parser", "@formulajs/formulajs"],
    npm: ["fflate@0.8.3", "fast-xml-parser@5.12.0", "fast-formula-parser@1.0.19", "@formulajs/formulajs@4.6.1"],
    binaries: ["node"],
    apt: [],
    brew: ["node"],
  },
  "connect-data": {
    python: [],
    pip: [],
    binaries: [],
    apt: [],
    brew: [],
  },
  onboarding: {
    python: [],
    pip: [],
    binaries: [],
    apt: [],
    brew: [],
  },
};

// Union of all pip / apt / brew deps across the manifest. Used by the
// Dockerfile-time installer to bake everything into the image, and by the
// dev-side doctor script to print fresh-machine setup commands.
export function aggregateSkillDeps(): {
  pip: string[];
  npm: string[];
  apt: string[];
  brewFormulas: string[];
  brewCasks: string[];
} {
  const pip = new Set<string>();
  const npm = new Set<string>();
  const apt = new Set<string>();
  const brewFormulas = new Set<string>();
  const brewCasks = new Set<string>();
  for (const deps of Object.values(KNOWN_SKILL_DEPS)) {
    for (const pkg of deps.pip) pip.add(pkg);
    for (const pkg of deps.npm ?? []) npm.add(pkg);
    for (const pkg of deps.apt) apt.add(pkg);
    for (const entry of deps.brew) {
      if (entry.startsWith("--cask ")) brewCasks.add(entry.slice(7));
      else brewFormulas.add(entry);
    }
  }
  return {
    pip: [...pip],
    npm: [...npm],
    apt: [...apt],
    brewFormulas: [...brewFormulas],
    brewCasks: [...brewCasks],
  };
}

/**
 * Synthesise a SkillDeps record from raw SKILL.md frontmatter — used
 * by the doctor for community skills installed under ~/.openneko/
 * skills/ that don't have a hand-maintained KNOWN_SKILL_DEPS entry.
 *
 * Only the binary-presence check matters here: we can't reliably map
 * a binary name (e.g. `blogwatcher-cli`) to an apt/brew package name,
 * so we record the binary for the OK/MISSING report and leave apt/brew
 * empty (operators install community-skill binaries manually).
 *
 * Python imports declared in skill prose aren't parsed — too varied
 * across community skills to extract reliably.
 */
export function synthesizeSkillDeps(prereq: {
  commands?: string[];
  envVars?: string[];
}): SkillDeps {
  return {
    python: [],
    pip: [],
    binaries: [...(prereq.commands ?? [])],
    apt: [],
    brew: [],
  };
}
