export type WorkFailurePresentation = {
  summary: string;
  detail: string;
  technical: boolean;
};

function httpStatus(message: string): number | null {
  if (!message.startsWith("HTTP ")) return null;
  const separator = message.indexOf(":", 5);
  const statusText = message.slice(5, separator === -1 ? undefined : separator).trim();
  const status = Number(statusText);
  return Number.isInteger(status) && status >= 400 && status <= 599
    ? status
    : null;
}

function modelStatus(message: string): number | null {
  const match = /\bmodel_http_(\d{3})\b/.exec(message);
  return match ? Number(match[1]) : null;
}

const spendingLimit =
  /\b(spend(ing)?[ _](cap|limit)|quota|billing|credit balance|insufficient[_ ]credits?|insufficient[_ ]funds|payment required)\b/;

const modelBusy = /\b(overloaded|unavailable|resource[_ ]exhausted|rate[_ ]limit|reason busy)/;

function isHtmlResponse(message: string): boolean {
  const lower = message.toLowerCase();
  return (
    lower.includes("<!doctype html") ||
    lower.includes("<html") ||
    lower.includes("<head") ||
    lower.includes("<body")
  );
}

/**
 * Converts agent/runtime failures into operator-facing copy. Technical bodies
 * remain available behind a Disclosure, but never become the primary answer.
 */
export function presentWorkFailure(message: string): WorkFailurePresentation {
  const detail = message.trim() || "No technical detail was provided.";
  const lower = detail.toLowerCase();
  const status = httpStatus(detail);
  const html = isHtmlResponse(detail);
  const model = modelStatus(detail);
  const providerStatus = model ?? status;

  if (
    model === 402 ||
    (providerStatus !== null && spendingLimit.test(lower))
  ) {
    return {
      summary:
        "The AI model account has reached its spending limit. Ask an administrator to raise the limit with the model provider, then try again.",
      detail,
      technical: true,
    };
  }

  if (
    model === 401 ||
    model === 403 ||
    lower.includes("valid api key") ||
    lower.includes("invalid api key") ||
    lower.includes("authentication failed") ||
    lower.includes("unauthorized")
  ) {
    return {
      summary:
        "The AI model refused its key. Ask an administrator to check the model key in Settings.",
      detail,
      technical: true,
    };
  }

  if (
    lower.includes("package is required for the anthropic provider")
  ) {
    return {
      summary:
        "The selected model provider is unavailable in this OpenNeko installation. Update the agent runtime, then retry.",
      detail,
      technical: true,
    };
  }

  if (status === 404) {
    return {
      summary:
        "The selected model is not available from this provider. Check the model name and account access, then retry.",
      detail,
      technical: true,
    };
  }

  if (html) {
    return {
      summary:
        "OpenNeko could not load this result. Retry it; if the problem continues, check the server logs.",
      detail:
        "The server returned an HTML error response. Its contents are omitted from the conversation.",
      technical: true,
    };
  }

  if (
    providerStatus === 429 ||
    (model !== null && model >= 500) ||
    [502, 503, 504, 529].includes(providerStatus ?? 0) ||
    (providerStatus !== null && modelBusy.test(lower))
  ) {
    return {
      summary: "The AI model is busy. Try again in a few minutes.",
      detail,
      technical: true,
    };
  }

  if (status !== null || lower.startsWith("internal error:")) {
    return {
      summary:
        "OpenNeko could not complete this run. Retry it; if the problem continues, check the agent setup.",
      detail,
      technical: true,
    };
  }

  return {
    summary:
      "OpenNeko could not complete this run. Retry it; if the problem continues, check the technical details.",
    detail,
    technical: false,
  };
}
