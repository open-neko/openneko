import { afterEach, describe, expect, it, vi } from "vitest";
import {
  callGraphjinMcpTool
} from "../src/graphjin/mcp-client";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("DeepORG stateless MCP client", () => {
  it("calls a native tool and accepts Streamable HTTP SSE responses", async () => {
    const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => {
      expect(JSON.parse(String(init?.body))).toMatchObject({
        method: "tools/call",
        params: {
          name: "query_catalog",
          arguments: { search: "orders" },
          _meta: {
            "io.modelcontextprotocol/protocolVersion": "2026-07-28",
            "io.modelcontextprotocol/clientCapabilities": {},
            "io.modelcontextprotocol/clientInfo": {
              name: "openneko",
              version: "1.0.0",
            },
          },
        },
      });
      expect(init?.headers).toMatchObject({
        "MCP-Protocol-Version": "2026-07-28",
        "Mcp-Method": "tools/call",
        "Mcp-Name": "query_catalog",
      });
      return new Response(
        'event: message\ndata: {"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"{\\"cards\\":[]}"}],"structuredContent":{"cards":[]},"_meta":{"graphjin":{"revision":"rev-7"}}}}\n\n',
        { headers: { "content-type": "text/event-stream" } },
      );
    });
    vi.stubGlobal("fetch", fetchMock);

    const result = await callGraphjinMcpTool(
      { baseUrl: "https://graphjin.example/api/v1/mcp" },
      { name: "query_catalog", arguments: { search: "orders" } },
    );
    expect(result.content).toEqual([
      { type: "text", text: '{"cards":[]}' },
    ]);
    expect(result.structuredContent).toEqual({ cards: [] });
    expect(result._meta).toEqual({ graphjin: { revision: "rev-7" } });
  });

  it("surfaces JSON-RPC tool errors with their code and data", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        new Response(
          JSON.stringify({
            jsonrpc: "2.0",
            id: 3,
            error: {
              code: -32602,
              message: "invalid table",
              data: { table: "missing" },
            },
          }),
          { headers: { "content-type": "application/json" } },
        ),
      ),
    );

    await expect(
      callGraphjinMcpTool(
        { baseUrl: "https://graphjin.example/api/v1/mcp" },
        { name: "describe_table", arguments: { table: "missing" } },
      ),
    ).rejects.toThrow(/-32602.*invalid table.*missing/);
  });
});
