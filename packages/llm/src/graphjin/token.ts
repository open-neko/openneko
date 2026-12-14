import { createHmac, timingSafeEqual } from "node:crypto";
import { deriveSigningSecret } from "@neko/secret-crypt";

/** The base64 secret to paste into the DeepORG `auth.jwt.secret` config. */
function graphjinSigningSecretB64(orgId: string): string {
  return deriveSigningSecret(`graphjin:${orgId}`).toString("base64");
}

/**
 * The HMAC key for token signing. DeepORG uses the config string
 * LITERALLY as the key (it does not base64-decode `auth.jwt.secret`),
 * so both sides key off the base64 STRING — verified live against
 * 3.18.37 sources mode (a raw-bytes key resolves every token to anon).
 */
function graphjinSigningSecret(orgId: string): Buffer {
  return Buffer.from(graphjinSigningSecretB64(orgId), "utf8");
}

type GraphjinTokenClaims = {
  sub: string;
  role: string;
  roles?: string[];
  groups?: string[];
  account_id?: string;
  org_id: string;
  iat: number;
  exp: number;
};

/** Verify + decode (used by tests and any local enforcement point). */
export function verifyGraphjinToken(
  token: string,
  orgId: string,
  nowMs = Date.now(),
): GraphjinTokenClaims | null {
  const parts = token.split(".");
  if (parts.length !== 3) return null;
  const [header, payload, signature] = parts as [string, string, string];
  const expected = createHmac("sha256", graphjinSigningSecret(orgId))
    .update(`${header}.${payload}`)
    .digest("base64url");
  const a = Buffer.from(signature);
  const b = Buffer.from(expected);
  if (a.length !== b.length || !timingSafeEqual(a, b)) return null;
  let claims: GraphjinTokenClaims;
  try {
    claims = JSON.parse(
      Buffer.from(payload, "base64url").toString("utf8"),
    ) as GraphjinTokenClaims;
  } catch {
    return null;
  }
  if (claims.org_id !== orgId) return null;
  if (claims.account_id !== undefined && claims.account_id !== orgId) return null;
  if (claims.exp * 1000 <= nowMs) return null;
  return claims;
}
