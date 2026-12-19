import { expect } from "vitest";
import { body, type Case } from "../src/case";

export const authCases: Case[] = [
  { op: "GET /version", name: "reports the version", as: "anonymous", status: 200 },
  { op: "GET /auth/status", name: "reports the sign-in provider", as: "anonymous", status: 200 },
  {
    op: "GET /auth/session", name: "names the device token's user", status: 200,
    check: (r) => expect(body(r)).toMatchObject({ user: { id: "contract-admin" }, role: "admin", signedIn: true }),
  },
  {
    op: "GET /auth/session", name: "reports no user without a credential", as: "anonymous", status: 200,
    check: (r) => expect(body(r).signedIn).toBe(false),
  },
  {
    op: "GET /auth/begin", name: "sends a magic-link sign-in without an email back to sign-in", as: "anonymous", status: 302,
    check: (r) => expect(r.headers.get("location")).toMatch(/\/signin/),
  },
  { op: "GET /auth/callback", name: "sends a callback without state back to sign-in", as: "anonymous", status: 302 },
  {
    op: "POST /auth/device/code", name: "starts a device sign-in", as: "anonymous", status: 200,
    request: { body: { name: "Contract phone" } },
    check: (r, c) => {
      c.ids.deviceCode = String(body(r).deviceCode);
      c.ids.userCode = String(body(r).userCode);
    },
  },
  {
    op: "GET /auth/device/approve", name: "refuses a lookup from a device token", status: 403,
    request: (c) => ({ query: { code: c.ids.userCode } }),
  },
  {
    op: "GET /auth/device/approve", name: "refuses an anonymous lookup", as: "anonymous", status: 401,
    request: (c) => ({ query: { code: c.ids.userCode } }),
  },
  {
    op: "POST /auth/device/token", name: "waits for the approval", as: "anonymous", status: 400,
    request: (c) => ({ body: { deviceCode: c.ids.deviceCode } }),
    check: (r) => expect(body(r).error).toBe("authorization_pending"),
  },
  {
    op: "POST /auth/device/approve", name: "refuses an approval from a device token", status: 403,
    request: (c) => ({ body: { userCode: c.ids.userCode, approve: true } }),
  },
  {
    op: "POST /auth/device/token", name: "refuses an unknown device code", as: "anonymous", status: 400,
    request: { body: { deviceCode: "not-a-real-code" } },
  },
  {
    op: "POST /auth/oauth/register", name: "registers an MCP client", as: "anonymous", status: 201,
    request: { body: { client_name: "Contract client", redirect_uris: ["http://127.0.0.1/callback"] } },
    check: (r) => expect(String(body(r).client_id)).not.toBe(""),
  },
  {
    op: "POST /auth/oauth/register", name: "refuses a return address that is not a web address", as: "anonymous", status: 400,
    request: { body: { client_name: "Contract client", redirect_uris: ["ftp://example.com/callback"] } },
  },
  {
    op: "POST /auth/oauth/token", name: "refuses an unknown grant type", as: "anonymous", status: 400,
    request: { raw: { body: "grant_type=password", type: "application/x-www-form-urlencoded" } },
    check: (r) => expect(body(r).error).toBe("unsupported_grant_type"),
  },
  { op: "GET /my/oauth/authorize", name: "refuses a device token", status: 403 },
  { op: "GET /my/oauth/authorize", name: "refuses a revoked token", as: "revoked", status: 401 },
  { op: "POST /my/oauth/authorize", name: "refuses a device token", status: 403, request: { body: { approve: true } } },
  {
    op: "POST /auth/setup-key", name: "sends a key back to sign-in when no setup key is in use", as: "anonymous", status: 303,
    check: (r) => expect(r.headers.get("location")).toMatch(/\/signin/),
  },
  { op: "POST /auth/logout", name: "ends a session that does not exist", as: "anonymous", status: 200 },
  {
    op: "POST /auth/logout", name: "takes the push endpoint of a session that does not exist", as: "anonymous", status: 200,
    request: { body: { pushEndpoint: "https://push.example.com/contract" } },
  },
];
