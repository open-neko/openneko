# @neko/llm

This package holds TypeScript helpers, types and fixtures. No OpenNeko process
runs it. In 6.0.0, `openneko web` runs the agent's tools and the host model
calls in Go (`apps/openneko/internal/webfront`, `apps/openneko/internal/llm`).
`openneko serve` runs each agent turn in a confined runner.

## Who uses it

- **The web app.** Vite builds `apps/web` with the imports below. The release
  holds the built files, not this package.
  - `work/answer-expression` and `work/answer-tool-check`: the A2UI answer
    blocks.
  - `workflows/fences` and `workflows/fence-schemas`: the rule chat bubble.
  - `library/formats` and the types of `work` and
    `graphjin/pack-user-connections`.
- **The evals.** The scripts and tests in `packages/evals` use it to seed an
  install and to read a run (`work`, `workflows`, `secrets`, `files`,
  `graphjin`).
- **Repository scripts.** `scripts/skill-doctor.ts` reads the skill
  dependency list in `src/work/skill-deps.ts`. `scripts/dev-up.sh` reads the
  DeepORG version from `src/graphjin/version.ts`.

## Files that ship

`assets/builtin-skills` holds the built-in skills. The Dockerfile and
`scripts/build-native-release.sh` copy that folder into
`share/openneko/skills/builtin`. A test in `apps/openneko/assets` checks both
copies.

## Fixtures that Go tests share

- `test/fixtures/graphjin-persisted-config.yml`: a saved DeepORG config.
  `apps/openneko/internal/gjhost` reads it.
- `src/work/prompt.ts`: the chat prompt text.
  `apps/openneko/internal/webfront` compares its prompt with it.

The model catalog, the task routes, the prices and all spend code live in Go
only (`apps/openneko/internal/llm`, `apps/openneko/internal/webfront`,
`apps/ax-harness/catalog`).

When you change one of these, change the Go code in the same commit.

## Tests

```sh
pnpm --filter @neko/llm test
```

The tests in `test/integration` skip unless their service answers.
