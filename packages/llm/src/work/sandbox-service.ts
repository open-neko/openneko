/** The bundled skills that run scripts. Without a sandbox no run sees them. */
const SANDBOX_SKILLS: ReadonlySet<string> = new Set(["docx", "pdf", "pptx", "skill-creator", "xlsx"]);

type SandboxConfig = { url: string; key?: string };

function sandboxConfig(env: NodeJS.ProcessEnv = process.env): SandboxConfig | undefined {
  const url = env.OPENNEKO_SANDBOX_URL?.trim();
  if (!url) return undefined;
  return { url, ...(env.OPENNEKO_SANDBOX_KEY ? { key: env.OPENNEKO_SANDBOX_KEY } : {}) };
}

export function skillRunnable(name: string, sandboxOn: boolean = sandboxConfig() !== undefined): boolean {
  return !SANDBOX_SKILLS.has(name) || sandboxOn;
}
