import { describe, expect, it } from "vitest";
import { presentWorkFailure } from "../../src/lib/work-failure";

describe("Work failure presentation", () => {
  it("replaces provider credential bodies with an actionable summary", () => {
    const failure = presentWorkFailure(
      'HTTP 400: [{ "error": { "message": "Please pass a valid API key" } }]',
    );

    expect(failure.summary).toBe(
      "The AI model refused its key. Ask an administrator to check the model key in Settings.",
    );
    expect(failure.technical).toBe(true);
    expect(failure.detail).toContain("HTTP 400");
  });

  it("names a reached spending limit and keeps the provider error in the details", () => {
    const message =
      "ax run failed: model_http_403: model error: status 403, type AxAIServiceStatusError, reason spending_limit";
    const failure = presentWorkFailure(message);

    expect(failure.summary).toBe(
      "The AI model account has reached its spending limit. Ask an administrator to raise the limit with the model provider, then try again.",
    );
    expect(failure.detail).toBe(message);
    expect(failure.technical).toBe(true);
    expect(
      presentWorkFailure(
        "ax run failed: model_http_429: model error: status 429, code insufficient_quota, reason spending_limit",
      ).summary,
    ).toContain("spending limit");
    expect(presentWorkFailure("ax run failed: model_http_402").summary).toContain(
      "spending limit",
    );
  });

  it("names a refused model key", () => {
    for (const message of [
      "ax run failed: model_http_401: model error: status 401, reason key_refused",
      "ax run failed: model_http_403: model error: status 403, code permission_denied, reason key_refused",
    ]) {
      expect(presentWorkFailure(message).summary).toBe(
        "The AI model refused its key. Ask an administrator to check the model key in Settings.",
      );
    }
  });

  it("names a busy or unavailable model", () => {
    for (const message of [
      "ax run failed: model_http_429: model error: status 429, reason busy",
      "ax run failed: model_http_529: model error: status 529, type overloaded_error, reason busy",
      "ax run failed: model_http_503: model error: status 503, reason busy",
    ]) {
      const failure = presentWorkFailure(message);
      expect(failure.summary).toBe("The AI model is busy. Try again in a few minutes.");
      expect(failure.detail).toBe(message);
    }
  });

  it("explains a missing managed provider dependency without asking the operator to pip install", () => {
    const failure = presentWorkFailure(
      "Internal error: The 'anthropic' package is required for the Anthropic provider.",
    );

    expect(failure.summary).toContain("unavailable in this OpenNeko installation");
    expect(failure.summary).not.toContain("pip install");
    expect(failure.technical).toBe(true);
  });

  it("never includes an HTML response body in the rendered technical detail", () => {
    const failure = presentWorkFailure(
      "HTTP 500: <!doctype html><html><body>framework trace</body></html>",
    );

    expect(failure.summary).toContain("could not load this result");
    expect(failure.detail).not.toContain("<html");
    expect(failure.detail).toContain("contents are omitted");
  });

  it("does not mistake ordinary assistant prose for a transport failure", () => {
    const failure = presentWorkFailure(
      "Revenue increased in August after the enterprise renewal closed.",
    );

    expect(failure.technical).toBe(false);
  });
});
