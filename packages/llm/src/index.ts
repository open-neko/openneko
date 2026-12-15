/**
 * @neko/llm — shared LLM machinery: providers, agents, classifier.
 *
 * apps/web and apps/worker consume this package.
 */

export * from "./agent-backend";
export {
  detectUpstreamError,
} from "./agent-error";
export * from "./work";
export * from "./library";
export * from "./workflows";
export * from "./graphjin";

export { runEmbeddingIndexJob } from "./embedding-jobs";
