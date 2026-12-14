import { createHash } from "node:crypto";

export type PackOAuthConnection = {
  key: string;
  providerLabel: string;
  scope: "deployment" | "user";
  experience?: { description: string; setupInstructions?: string; helpUrl?: string };
  authorizationUrl: string;
  tokenUrl: string;
  userInfoUrl: string;
  clientIdInput: string;
  clientSecret: string;
  accessToken: string;
  refreshToken: string;
  scopes: string[];
  authorizationParams?: Record<string, string>;
  accountIdField: string;
  accountLabelField: string;
};

export type PackOAuthTokens = {
  accessToken: string;
  refreshToken?: string;
  expiresAt: string;
  scopes: string[];
};

function formBody(values: Record<string, string>): URLSearchParams {
  return new URLSearchParams(Object.entries(values).filter(([, value]) => value !== ""));
}

async function providerJson(
  response: Response,
  operation: string,
): Promise<Record<string, unknown>> {
  if (!response.ok) {
    throw new Error(`${operation} failed with HTTP ${response.status}`);
  }
  const value = await response.json().catch(() => null);
  if (!value || typeof value !== "object" || Array.isArray(value)) {
    throw new Error(`${operation} returned an invalid JSON response`);
  }
  return value as Record<string, unknown>;
}

function parseTokens(
  value: Record<string, unknown>,
  fallbackRefreshToken = "",
  fallbackScopes: string[] = [],
): PackOAuthTokens {
  if (typeof value.access_token !== "string" || !value.access_token) {
    throw new Error("OAuth token response did not contain an access token");
  }
  const expiresIn = Number(value.expires_in);
  if (!Number.isFinite(expiresIn) || expiresIn <= 0) {
    throw new Error("OAuth token response did not contain a valid expiry");
  }
  const scope = typeof value.scope === "string"
    ? value.scope.split(/\s+/).filter(Boolean)
    : fallbackScopes;
  return {
    accessToken: value.access_token,
    ...(typeof value.refresh_token === "string" && value.refresh_token
      ? { refreshToken: value.refresh_token }
      : fallbackRefreshToken
        ? { refreshToken: fallbackRefreshToken }
        : {}),
    expiresAt: new Date(Date.now() + expiresIn * 1_000).toISOString(),
    scopes: scope,
  };
}

export async function refreshPackOAuthToken(input: {
  connection: PackOAuthConnection;
  clientId: string;
  clientSecret: string;
  refreshToken: string;
  scopes: string[];
  fetchImpl?: typeof fetch;
}): Promise<PackOAuthTokens> {
  const fetchImpl = input.fetchImpl ?? fetch;
  const response = await fetchImpl(input.connection.tokenUrl, {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: formBody({
      grant_type: "refresh_token",
      client_id: input.clientId,
      client_secret: input.clientSecret,
      refresh_token: input.refreshToken,
    }),
    signal: AbortSignal.timeout(30_000),
  });
  return parseTokens(
    await providerJson(response, "OAuth token refresh"),
    input.refreshToken,
    input.scopes,
  );
}

export function packConnectionHeader(packId: string, connectionKey: string): string {
  return `X-OpenNeko-Pack-${createHash("sha256").update(JSON.stringify([packId, connectionKey])).digest("hex").slice(0, 24)}`;
}
