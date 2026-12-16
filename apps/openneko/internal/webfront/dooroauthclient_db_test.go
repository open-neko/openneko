package webfront

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

// The client of the MCP SDK finds the sign-in data from the refused request,
// registers, gets a code and a token, and lists the tools.
func TestDoorOAuthWithTheSDKClient(t *testing.T) {
	f, db := signedInChatFront(t)
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	f.API.PublicURL, f.Gate.PublicURL = srv.URL, srv.URL

	approvals := 0
	handler, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName:   "SDK client",
			RedirectURIs: []string{"http://localhost/callback"},
			GrantTypes:   []string{"authorization_code", "refresh_token"},
		}},
		RedirectURL: "http://localhost/callback",
		AuthorizationCodeFetcher: func(_ context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			approvals++
			page, err := url.Parse(args.URL)
			if err != nil {
				return nil, err
			}
			if page.Path != oauthAuthorizePath {
				t.Errorf("the client opens %s", page.Path)
			}
			body, _ := json.Marshal(map[string]any{"approve": true, "query": page.RawQuery})
			w := call(f, "POST", "/api/v1/my/oauth/authorize", string(body), jsonHeader(sessionCookie("member")))
			if w.Code != 200 {
				t.Fatalf("approve: %d %s", w.Code, w.Body)
			}
			back, err := url.Parse(decode(t, w)["redirect"].(string))
			if err != nil {
				return nil, err
			}
			q := back.Query()
			return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + doorPath, OAuthHandler: handler}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) == 0 || approvals != 1 {
		t.Fatalf("%d tools, %d approvals", len(tools.Tools), approvals)
	}
	if row := rowText(t, db, `select name || ':' || user_id from app_device where oauth_client_id is not null`); row != "SDK client:member" {
		t.Fatalf("row %q", row)
	}
}
