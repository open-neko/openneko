import { describe, expect, it } from "vitest";
import {
  detectUpstreamError,
} from "../src/agent-error";

describe("detectUpstreamError", () => {
  it("classifies explicit provider authentication failures", () => {
    const error = detectUpstreamError("OpenAI HTTP 401: invalid API key");

    expect(error?.kind).toBe("auth");
    expect(error?.message).toContain("Provider authentication failed");
  });
  it("does not classify an unscoped unauthorized message as provider auth", () => {
    expect(detectUpstreamError("Unauthorized to read the requested table")).toBeNull();
  });
});
