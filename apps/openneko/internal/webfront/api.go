package webfront

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"log"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"github.com/open-neko/neko/apps/openneko/internal/jobs"
	"github.com/open-neko/neko/apps/openneko/internal/llm"
)

// API answers the routes that moved from Node to Go. A route it does not
// hold goes to Node.
type API struct {
	// Shared keeps the agent folder in step with the other copies of web.
	// It is nil on a laptop.
	Shared  SharedFolders
	Gate    *Gate
	DB      *pgxpool.Pool
	Version string
	// PublicURL overrides OPENNEKO_PUBLIC_URL; tests set it.
	PublicURL string
	// AppURL overrides OPENNEKO_APP_URL; tests set it.
	AppURL string
	// AuditWebhook overrides OPENNEKO_AUDIT_FAILURE_WEBHOOK_URL.
	AuditWebhook string
	// Development drops the request scheme from the Secure cookie rule.
	Development bool
	// AgentConcurrencyRefresh is how often the Concurrent jobs setting is read
	// again; zero means 30 seconds.
	AgentConcurrencyRefresh time.Duration
	// SecretsDir overrides the config folder that holds secrets.json.
	SecretsDir string
	// ComputerURL names the computer service for the bots; empty means no
	// bot has a computer. ComputerKey is its bearer key.
	ComputerURL, ComputerKey string

	personHub eventHub
	// SignInClient overrides the HTTP client for outbound sign-in and SSO
	// setup calls; tests set it.
	SignInClient *http.Client
	// DirectorySource replaces the Scalekit directory; tests set it.
	DirectorySource DirectorySource
	// Resolver resolves the host of a pack source at install. Web starts
	// with net.DefaultResolver; nil also uses it.
	Resolver   HostResolver
	inboundMu  sync.Mutex
	inbound    *channelLoops
	settingsMu sync.Mutex
	// Jobs adds River jobs in a route's transaction.
	Jobs *jobs.Inserter
	// MetricsRefresh lets the metric_refresh jobs run; see jobs.MetricsRefreshOn.
	MetricsRefresh bool
	// GJ is the store of the customer DeepORG configuration; tests set it.
	GJ *gjstore.Store
	// OpenGraphJinStore opens GJ at its first use.
	OpenGraphJinStore func(ctx context.Context) (*gjstore.Store, error)
	gjMu              sync.Mutex
	// DBRole is the role that a password change rotates; "" means neko.
	DBRole string
	// Restart stops the web process after a password change when
	// OPENNEKO_RESTART_WEB_ON_PASSWORD_CHANGE is 1.
	Restart func()
	// Gateway, Embedder and GoogleToken override the host model calls; tests
	// set them.
	Gateway     llm.Gateway
	Embedder    llm.Embedder
	GoogleToken llm.TokenFunc
	// Door holds the model keys for the calls that serve makes.
	Door       *llm.KeyDoor
	doorMu     sync.Mutex
	egressGate sandboxEgressGate
	doorPath   string
	// ResearchURL overrides the Perplexity chat URL; tests set it.
	ResearchURL string
	// EvalTrace receives every run's semantic trace; nil records nothing.
	EvalTrace *EvalTrace

	once   sync.Once
	routes map[string]map[string]http.HandlerFunc

	doorOnce    sync.Once
	doorHandler http.Handler
	orgMu       sync.Mutex
	orgID       string

	packDoorOnce    sync.Once
	packDoorHandler http.Handler
	packChecks      packCheckCache

	hookWaiters atomic.Int64
	runs        runRegistry
	slots       agentSlots
	hostProv    hostProvision
	runStarts   keyedMutex
	eventScrub  eventScrubber

	turnResolve func(ctx context.Context, orgID string) (*llm.AxBackendConfig, map[string]string, error)
	turnCore    func(ctx context.Context, in agentCoreInput) (axRunResult, error)
	jobTools    func(turnBinding) toolBackend
	gatherLearn func(ctx context.Context, wf workflowRecord, hash string, runs []tracedRun, baseline gatherBaseline, feedback string)
	gatherTools func(turnBinding) toolBackend
	// gatherScriptRun stands in for the sandbox in tests.
	gatherScriptRun   func(ctx context.Context, orgRoot, runRoot, org, label, script string) (string, error)
	gatherLearnScript func(ctx context.Context, wf workflowRecord)
	// gatherDecide stands in for the Decisions task in tests.
	gatherDecide func(ctx context.Context, orgID string, program llm.Program, values map[string]any) (llm.Result, error)
	gatherAsk    func(ctx context.Context, j agentJob) (string, error)

	auditMu          sync.Mutex
	auditFailures    int
	lastAuditFailure *auditFailure

	schedMu    sync.Mutex
	schedState schedulerRuntimeState

	GroupGrantsDelay     time.Duration
	GroupGrantsRun       func(orgID string) error
	GroupGrantsScheduled func(orgID string)
	GroupGrantsDeps      func(orgID string) groupGrantsDeps
	groupGrantsMu        sync.Mutex
	groupGrantsTimers    map[string]*time.Timer
}

// HostResolver resolves a host name to its addresses. *net.Resolver is one.
type HostResolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// GoRoutes lists the /api/v1 routes that Go answers, by method.
// TestGoRoutesInContract checks each one against api/openapi.yaml, and
// apps/web/test/api/openapi-contract.test.ts reads this map as text.
var GoRoutes = map[string][]string{
	"/api/v1/version":                                             {"GET"},
	"/api/v1/auth/status":                                         {"GET"},
	"/api/v1/auth/session":                                        {"GET"},
	"/api/v1/auth/begin":                                          {"GET"},
	"/api/v1/auth/callback":                                       {"GET"},
	"/api/v1/auth/logout":                                         {"POST"},
	"/api/v1/auth/setup-key":                                      {"POST"},
	"/api/v1/auth/device/code":                                    {"POST"},
	"/api/v1/auth/device/token":                                   {"POST"},
	"/api/v1/auth/device/approve":                                 {"GET", "POST"},
	"/api/v1/sso/setup/status":                                    {"GET"},
	"/api/v1/sso/setup/environments":                              {"GET"},
	"/api/v1/sso/setup/organizations":                             {"GET"},
	"/api/v1/sso/setup/credentials-info":                          {"GET"},
	"/api/v1/sso/setup/ids":                                       {"POST"},
	"/api/v1/sso/setup/credentials":                               {"POST"},
	"/api/v1/sso/setup/generate-portal-link":                      {"POST"},
	"/api/v1/sso/setup/check":                                     {"POST"},
	"/api/v1/profile":                                             {"GET", "PATCH"},
	"/api/v1/auth/oauth/register":                                 {"POST"},
	"/api/v1/auth/oauth/token":                                    {"POST"},
	"/api/v1/my/oauth/authorize":                                  {"GET", "POST"},
	"/api/v1/my/door-tokens":                                      {"GET", "POST"},
	"/api/v1/my/door-tokens/{deviceId}":                           {"DELETE"},
	"/api/v1/my/computer":                                         {"GET", "PATCH"},
	"/api/v1/my/computer/screen":                                  {"GET"},
	"/api/v1/my/computer/screen/stream":                           {"GET"},
	"/api/v1/my/events":                                           {"GET"},
	"/api/v1/my/computer/input":                                   {"POST"},
	"/api/v1/my/vault":                                            {"GET", "POST"},
	"/api/v1/my/vault/{itemId}":                                   {"PATCH", "DELETE"},
	"/api/v1/my/pack-accounts":                                    {"GET"},
	"/api/v1/my/pack-accounts/{packId}/{connectionKey}":           {"POST", "DELETE"},
	"/api/v1/my/passkeys":                                         {"GET", "POST"},
	"/api/v1/my/passkeys/challenge":                               {"POST"},
	"/api/v1/my/passkeys/{passkeyId}":                             {"DELETE"},
	"/api/v1/my/push-subscriptions":                               {"GET", "POST"},
	"/api/v1/my/push-subscriptions/{subscriptionId}":              {"DELETE"},
	"/api/v1/observations":                                        {"GET"},
	"/api/v1/outputs":                                             {"GET"},
	"/api/v1/approvals":                                           {"GET"},
	"/api/v1/action-requests":                                     {"GET"},
	"/api/v1/action-requests/{actionRequestId}":                   {"GET", "PATCH"},
	"/api/v1/action-requests/{actionRequestId}/recheck":           {"POST"},
	"/api/v1/insights/ensure":                                     {"POST"},
	"/api/v1/work/memories":                                       {"GET"},
	"/api/v1/work/memories/decide":                                {"POST"},
	"/api/v1/work/memories/pending":                               {"GET"},
	"/api/v1/work/memories/pull":                                  {"GET", "POST"},
	"/api/v1/work/memories/{id}":                                  {"GET", "PATCH", "DELETE"},
	"/api/v1/work/memories/{id}/promote":                          {"POST"},
	"/api/v1/work/skills":                                         {"GET", "POST"},
	"/api/v1/work/skills/{name}":                                  {"GET", "DELETE"},
	"/api/v1/work/skills/{name}/file":                             {"GET", "PUT"},
	"/api/v1/work/skills/{name}/copy":                             {"POST"},
	"/api/v1/work/skills/{name}/share":                            {"POST"},
	"/api/v1/work/assets":                                         {"GET"},
	"/api/v1/work/audit/export":                                   {"GET"},
	"/api/v1/work/files/{path}":                                   {"GET"},
	"/api/v1/work/upload":                                         {"POST"},
	"/api/v1/library":                                             {"GET"},
	"/api/v1/library/upload":                                      {"POST"},
	"/api/v1/library/documents/{id}":                              {"GET", "DELETE"},
	"/api/v1/decide":                                              {"POST"},
	"/api/v1/worlds/records/{name}":                               {"GET", "PUT"},
	"/api/v1/work/threads":                                        {"GET", "POST"},
	"/api/v1/work/threads/{threadId}":                             {"GET", "DELETE"},
	"/api/v1/work/threads/{threadId}/truncate":                    {"POST"},
	"/api/v1/work/threads/{threadId}/runs/{runId}/timing":         {"POST"},
	"/api/v1/work/threads/{threadId}/runs/{runId}/approve-action": {"POST"},
	"/api/v1/work/runs/{runId}/events":                            {"GET"},
	"/api/v1/work/runs/{runId}/cancel":                            {"POST"},
	"/api/v1/work/threads/{threadId}/runs":                        {"POST"},
	"/api/v1/work/threads/{threadId}/runs/{runId}/events":         {"GET"},
	"/api/v1/workflows/{workflowId}/manual-runs":                  {"POST"},
	"/api/v1/mcp":                                                 {"POST"},
	"/api/v1/workflows":                                           {"GET"},
	"/api/v1/workflows/{workflowId}":                              {"GET", "PATCH", "DELETE"},
	"/api/v1/workflows/{workflowId}/adopt":                        {"POST"},
	"/api/v1/workflows/{workflowId}/gather":                       {"GET", "PATCH"},
	"/api/v1/workflows/{workflowId}/api-access":                   {"GET", "POST", "PATCH", "DELETE"},
	"/api/v1/workflows/{workflowId}/subscriptions":                {"GET", "POST"},
	"/api/v1/workflows/{workflowId}/subscriptions/dry-run":        {"POST"},
	"/api/v1/subscriptions/{subscriptionId}":                      {"PATCH", "DELETE"},
	"/api/v1/workflow-runs":                                       {"GET"},
	"/api/v1/hooks/{workflowId}":                                  {"POST"},
	"/api/v1/hooks/{workflowId}/result/{runId}":                   {"GET"},
	"/api/v1/hooks/packs/{packId}":                                {"POST"},
	"/api/v1/channels/{channelId}/inbound":                        {"POST"},
	"/api/v1/workflow-runs/{workflowRunId}":                       {"GET"},
	"/api/v1/workflow-runs/{workflowRunId}/artifact":              {"GET"},
	"/api/v1/workflows/{workflowId}/runs":                         {"POST"},
	"/api/v1/workflows/{workflowId}/runs/{runId}":                 {"GET"},
	"/api/v1/workflows/{workflowId}/runs/{runId}/artifact":        {"GET"},
	"/api/v1/settings/channel-identities":                         {"GET"},
	"/api/v1/settings/channel-identities/{id}":                    {"PATCH"},
	"/api/v1/settings/data-sources":                               {"GET", "PUT"},
	"/api/v1/settings/source-secrets":                             {"GET", "PUT", "DELETE"},
	"/api/v1/settings/install-policy":                             {"GET", "PATCH"},
	"/api/v1/settings/skill-learn":                                {"GET", "PATCH"},
	"/api/v1/settings/persona":                                    {"GET", "PUT"},
	"/api/v1/settings/source-check":                               {"POST"},
	"/api/v1/settings/file-sources":                               {"POST"},
	"/api/v1/settings/openapi-specs":                              {"GET", "POST"},
	"/api/v1/policies":                                            {"GET"},
	"/api/v1/onboarding/status":                                   {"GET"},
	"/api/v1/onboarding/wizard":                                   {"GET"},
	"/api/v1/onboarding/submit":                                   {"POST"},
	"/api/v1/settings/provider/test":                              {"POST"},
	"/api/v1/settings/provider":                                   {"GET", "PUT"},
	"/api/v1/settings/agent":                                      {"GET", "PUT"},
	"/api/v1/settings/data-source":                                {"GET", "PUT"},
	"/api/v1/settings/data-source/test":                           {"POST"},
	"/api/v1/settings/finish":                                     {"POST"},
	"/api/v1/admin/services":                                      {"GET"},
	"/api/v1/admin/overview":                                      {"GET"},
	"/api/v1/admin/graphjin/config":                               {"GET"},
	"/api/v1/admin/graphjin/sources":                              {"GET", "POST"},
	"/api/v1/admin/graphjin/tables":                               {"GET"},
	"/api/v1/admin/graphjin/operations":                           {"GET"},
	"/api/v1/admin/graphjin/history":                              {"GET"},
	"/api/v1/admin/graphjin/history/{id}":                         {"GET"},
	"/api/v1/admin/graphjin/history/{id}/restore":                 {"POST"},
	"/api/v1/policies/{policyId}":                                 {"GET", "PATCH"},
	"/api/v1/policies/{policyId}/pack-choice":                     {"POST"},
	"/api/v1/policies/proposals":                                  {"GET"},
	"/api/v1/policies/proposals/{proposalId}/confirm":             {"POST"},
	"/api/v1/policies/proposals/{proposalId}/reject":              {"POST"},
	"/api/v1/admin/team-proposals":                                {"GET"},
	"/api/v1/admin/team-proposals/{proposalId}/confirm":           {"POST"},
	"/api/v1/admin/team-proposals/{proposalId}/reject":            {"POST"},
	"/api/v1/admin/directory":                                     {"GET", "POST"},
	"/api/v1/admin/groups":                                        {"GET", "POST"},
	"/api/v1/admin/groups/{groupId}":                              {"GET", "PATCH", "DELETE"},
	"/api/v1/admin/groups/{groupId}/members":                      {"POST", "DELETE"},
	"/api/v1/admin/idp-rules":                                     {"GET", "POST"},
	"/api/v1/admin/idp-rules/{ruleId}":                            {"DELETE"},
	"/api/v1/admin/items":                                         {"GET"},
	"/api/v1/admin/item-grants":                                   {"GET", "POST", "DELETE"},
	"/api/v1/admin/data-access":                                   {"GET", "POST"},
	"/api/v1/admin/data-access/settings":                          {"GET", "PATCH"},
	"/api/v1/admin/data-access/tables":                            {"GET"},
	"/api/v1/admin/data-access/{ruleId}":                          {"DELETE"},
	"/api/v1/admin/users":                                         {"GET", "POST"},
	"/api/v1/admin/users/{userId}":                                {"PATCH"},
	"/api/v1/admin/users/{userId}/access":                         {"GET"},
	"/api/v1/admin/change-password":                               {"GET", "POST"},
	"/api/v1/admin/devices":                                       {"GET"},
	"/api/v1/admin/devices/{deviceId}":                            {"DELETE"},
	"/api/v1/admin/signin/status":                                 {"GET"},
	"/api/v1/admin/signin/provider":                               {"POST"},
	"/api/v1/admin/signin/email-provider":                         {"POST"},
	"/api/v1/admin/signin/test":                                   {"POST"},
	"/api/v1/admin/public-url":                                    {"GET", "PUT"},
	"/api/v1/admin/channels/settings":                             {"GET", "POST"},
	"/api/v1/admin/channels/replies":                              {"GET", "PUT"},
	"/api/v1/admin/release-notice":                                {"GET"},
	"/api/v1/admin/release-notice/dismiss":                        {"POST"},
	"/api/v1/admin/diagnosis":                                     {"POST"},
	"/api/v1/admin/spend":                                         {"GET", "PUT"},
	"/api/v1/admin/spend/alerts/{alertId}":                        {"DELETE"},
	"/api/v1/admin/spend/workflows/{workflowId}":                  {"PUT", "DELETE"},
	"/api/v1/admin/workflow-api-limits":                           {"GET", "PUT"},
	"/api/v1/admin/models":                                        {"GET", "POST"},
	"/api/v1/admin/models/{modelId}":                              {"PUT", "DELETE"},
	"/api/v1/admin/model-routes":                                  {"PUT"},
	"/api/v1/admin/packs":                                         {"GET"},
	"/api/v1/admin/packs/upload":                                  {"POST"},
	"/api/v1/admin/packs/{packId}/{action}":                       {"GET", "POST"},
	"/api/v1/admin/packs/{packId}/controls":                       {"GET", "POST"},
	"/api/v1/admin/reckon-webhooks":                               {"GET", "POST"},
	"/api/v1/admin/reckon-webhooks/{reckonWorkflowId}":            {"DELETE"},
	"/api/v1/bots":                                                {"GET", "POST"},
	"/api/v1/bots/{botId}":                                        {"GET", "PATCH", "DELETE"},
	"/api/v1/bots/{botId}/routines/{workflowId}":                  {"GET", "PATCH"},
	"/api/v1/bots/{botId}/schedules/{routineId}":                  {"PATCH", "DELETE"},
	"/api/v1/bots/{botId}/goals/{goalId}":                         {"PATCH", "DELETE"},
	"/api/v1/bots/{botId}/authority/{requestId}":                  {"GET", "POST"},
	"/api/v1/bots/{botId}/memories/{memoryId}":                    {"DELETE"},
	"/api/v1/bots/{botId}/files":                                  {"GET"},
	"/api/v1/bots/{botId}/computer-files/{path}":                  {"GET"},
	"/api/v1/group-chats":                                         {"GET", "POST"},
	"/api/v1/group-chats/{threadId}":                              {"GET", "DELETE"},
	"/api/v1/group-chats/{threadId}/messages":                     {"POST"},
	"/api/v1/group-chats/{threadId}/files":                        {"GET"},
	"/api/v1/bots/thread/{threadId}":                              {"GET"},
	"/api/v1/bots/thread/{threadId}/seen":                         {"POST"},
	"/api/v1/integrations/list":                                   {"GET"},
	"/api/v1/integrations/disconnect/{plugin}":                    {"POST"},
	"/api/v1/integrations/connect/{plugin}/start":                 {"GET"},
	"/api/v1/integrations/connect/{plugin}/callback":              {"GET"},
	"/api/v1/pack-accounts/{packId}/{connectionKey}":              {"GET", "POST", "DELETE"},
	"/api/v1/pack-accounts/{packId}/{connectionKey}/start":        {"POST"},
	"/api/v1/pack-accounts/{packId}/{connectionKey}/callback":     {"GET"},

	"/api/v1/work/threads/{threadId}/messages/{messageId}/reaction": {"PUT", "DELETE"},
}

// In a catchAll route the last {name} takes the rest of the path, as a Next
// [...name] route does.
var catchAll = map[string]bool{"/api/v1/work/files/{path}": true, "/api/v1/bots/{botId}/computer-files/{path}": true}

func (a *API) table() map[string]map[string]http.HandlerFunc {
	a.once.Do(func() {
		a.routes = map[string]map[string]http.HandlerFunc{
			"/api/v1/version":                                             {"GET": a.version},
			"/api/v1/auth/status":                                         {"GET": a.authStatus},
			"/api/v1/auth/session":                                        {"GET": a.authSession},
			"/api/v1/auth/begin":                                          {"GET": a.authBegin},
			"/api/v1/auth/callback":                                       {"GET": a.authCallback},
			"/api/v1/auth/logout":                                         {"POST": a.logout},
			"/api/v1/auth/setup-key":                                      {"POST": a.setupKeyEnter},
			"/api/v1/auth/device/code":                                    {"POST": a.deviceCode},
			"/api/v1/auth/device/token":                                   {"POST": a.deviceToken},
			"/api/v1/auth/device/approve":                                 {"GET": a.deviceRequest, "POST": a.deviceApprove},
			"/api/v1/sso/setup/status":                                    {"GET": a.ssoSetupStatus},
			"/api/v1/sso/setup/environments":                              {"GET": a.ssoSetupEnvironments},
			"/api/v1/sso/setup/organizations":                             {"GET": a.ssoSetupOrganizations},
			"/api/v1/sso/setup/credentials-info":                          {"GET": a.ssoSetupCredentialsInfo},
			"/api/v1/sso/setup/ids":                                       {"POST": a.ssoSetupIDs},
			"/api/v1/sso/setup/credentials":                               {"POST": a.ssoSetupCredentials},
			"/api/v1/sso/setup/generate-portal-link":                      {"POST": a.ssoSetupPortalLink},
			"/api/v1/sso/setup/check":                                     {"POST": a.ssoSetupCheck},
			"/api/v1/profile":                                             {"GET": a.profileGet, "PATCH": a.profilePatch},
			oauthResourceMetaPath:                                         {"GET": a.oauthResourceMeta},
			oauthResourceMetaPath + doorPath:                              {"GET": a.oauthResourceMeta},
			oauthServerMetaPath:                                           {"GET": a.oauthServerMeta},
			oauthRegisterPath:                                             {"POST": a.oauthRegister},
			oauthTokenPath:                                                {"POST": a.oauthToken},
			"/api/v1/my/oauth/authorize":                                  {"GET": a.oauthConsent, "POST": a.oauthDecide},
			"/api/v1/my/door-tokens":                                      {"GET": a.doorTokens, "POST": a.doorTokenCreate},
			"/api/v1/my/door-tokens/{deviceId}":                           {"DELETE": a.doorTokenDelete},
			"/api/v1/my/computer":                                         {"GET": a.computerInfo, "PATCH": a.computerSet},
			"/api/v1/my/computer/screen":                                  {"GET": a.computerScreen},
			"/api/v1/my/computer/screen/stream":                           {"GET": a.computerScreenStream},
			"/api/v1/my/events":                                           {"GET": a.personEventStream},
			"/api/v1/my/computer/input":                                   {"POST": a.computerInput},
			"/api/v1/my/vault":                                            {"GET": a.vaultItems, "POST": a.vaultItemCreate},
			"/api/v1/my/vault/{itemId}":                                   {"PATCH": a.vaultItemPatch, "DELETE": a.vaultItemDelete},
			"/api/v1/my/pack-accounts":                                    {"GET": a.personalPackAccounts},
			"/api/v1/my/pack-accounts/{packId}/{connectionKey}":           {"POST": a.personalPackAccount, "DELETE": a.personalPackAccount},
			"/api/v1/my/passkeys":                                         {"GET": a.passkeysList, "POST": a.passkeyCreate},
			"/api/v1/my/passkeys/challenge":                               {"POST": a.passkeyChallenge},
			"/api/v1/my/passkeys/{passkeyId}":                             {"DELETE": a.passkeyDelete},
			"/api/v1/my/push-subscriptions":                               {"GET": a.pushSubscriptionsList, "POST": a.pushSubscriptionCreate},
			"/api/v1/my/push-subscriptions/{subscriptionId}":              {"DELETE": a.pushSubscriptionDelete},
			"/api/v1/observations":                                        {"GET": a.observations},
			"/api/v1/outputs":                                             {"GET": a.outputs},
			"/api/v1/approvals":                                           {"GET": a.approvals},
			"/api/v1/action-requests":                                     {"GET": a.actionRequests},
			"/api/v1/action-requests/{actionRequestId}":                   {"GET": a.actionRequest, "PATCH": a.actionRequestDecision},
			"/api/v1/action-requests/{actionRequestId}/recheck":           {"POST": a.actionRequestRecheck},
			"/api/v1/insights/ensure":                                     {"POST": a.ensureInsights},
			"/api/v1/work/memories":                                       {"GET": a.workMemories},
			"/api/v1/work/memories/decide":                                {"POST": a.decidePendingMemory},
			"/api/v1/work/memories/pending":                               {"GET": a.pendingMemories},
			"/api/v1/work/memories/pull":                                  {"GET": a.memoryPullUpdates, "POST": a.applyMemoryPull},
			"/api/v1/work/memories/{id}":                                  {"GET": a.workMemory, "PATCH": a.personalizeMemory, "DELETE": a.forgetMemory},
			"/api/v1/work/memories/{id}/promote":                          {"POST": a.promoteMemory},
			"/api/v1/work/skills":                                         {"GET": a.workSkills, "POST": a.importSkill},
			"/api/v1/work/skills/{name}":                                  {"GET": a.workSkill, "DELETE": a.deleteSkill},
			"/api/v1/work/skills/{name}/file":                             {"GET": a.skillFileGet, "PUT": a.skillFilePut},
			"/api/v1/work/skills/{name}/copy":                             {"POST": a.copySkill},
			"/api/v1/work/skills/{name}/share":                            {"POST": a.shareSkill},
			"/api/v1/work/assets":                                         {"GET": a.workAssets},
			"/api/v1/work/audit/export":                                   {"GET": a.auditExport},
			"/api/v1/work/files/{path}":                                   {"GET": a.workFile},
			"/api/v1/work/upload":                                         {"POST": a.workUpload},
			"/api/v1/library":                                             {"GET": a.library},
			"/api/v1/library/upload":                                      {"POST": a.libraryUpload},
			"/api/v1/library/documents/{id}":                              {"GET": a.libraryDocumentGet, "DELETE": a.libraryDocumentDelete},
			"/api/v1/decide":                                              {"POST": a.modelDecide},
			"/api/v1/worlds/records/{name}":                               {"GET": a.worldRecord, "PUT": a.worldRecordSave},
			"/api/v1/work/threads":                                        {"GET": a.workThreads, "POST": a.createThread},
			"/api/v1/work/threads/{threadId}":                             {"GET": a.workThread, "DELETE": a.deleteThread},
			"/api/v1/work/threads/{threadId}/truncate":                    {"POST": a.truncateThread},
			"/api/v1/work/threads/{threadId}/runs/{runId}/timing":         {"POST": a.runTiming},
			"/api/v1/work/threads/{threadId}/runs/{runId}/approve-action": {"POST": a.approveRunAction},
			"/api/v1/work/runs/{runId}/events":                            {"GET": a.workRunEvents},
			"/api/v1/work/runs/{runId}/cancel":                            {"POST": a.cancelRun},
			"/api/v1/work/threads/{threadId}/runs":                        {"POST": a.startRun},
			"/api/v1/work/threads/{threadId}/runs/{runId}/events":         {"GET": a.runEventStream},
			"/api/v1/workflows/{workflowId}/manual-runs":                  {"POST": a.manualRun},
			"/api/v1/mcp":                                                 {"POST": a.door},
			"/api/v1/workflows":                                           {"GET": a.workflows},
			"/api/v1/workflows/{workflowId}":                              {"GET": a.workflowDetail, "PATCH": a.workflowPatch, "DELETE": a.workflowDelete},
			"/api/v1/workflows/{workflowId}/adopt":                        {"POST": a.workflowAdopt},
			"/api/v1/workflows/{workflowId}/gather":                       {"GET": a.workflowGatherGet, "PATCH": a.workflowGatherPatch},
			"/api/v1/workflows/{workflowId}/api-access": {"GET": a.workflowAPIAccessGet, "POST": a.workflowAPIAccessPost,
				"PATCH": a.workflowAPIAccessPatch, "DELETE": a.workflowAPIAccessDelete},
			"/api/v1/workflows/{workflowId}/subscriptions":         {"GET": a.workflowSubscriptions, "POST": a.createSubscription},
			"/api/v1/workflows/{workflowId}/subscriptions/dry-run": {"POST": a.subscriptionDryRun},
			"/api/v1/subscriptions/{subscriptionId}":               {"PATCH": a.subscriptionPatch, "DELETE": a.subscriptionDelete},
			"/api/v1/workflow-runs":                                {"GET": a.workflowRuns},
			"/api/v1/workflow-runs/{workflowRunId}":                {"GET": a.workflowRunDetail},
			"/api/v1/workflow-runs/{workflowRunId}/artifact":       {"GET": a.workflowRunArtifact},
			"/api/v1/hooks/{workflowId}":                           {"POST": a.hookStart},
			"/api/v1/hooks/{workflowId}/result/{runId}":            {"GET": a.hookResult},
			"/api/v1/hooks/packs/{packId}":                         {"POST": a.packEvent},
			"/api/v1/channels/{channelId}/inbound":                 {"POST": a.channelWebhook},
			"/api/v1/workflows/{workflowId}/runs":                  {"POST": a.workflowAPIStart},
			"/api/v1/workflows/{workflowId}/runs/{runId}":          {"GET": a.workflowAPIRun},
			"/api/v1/workflows/{workflowId}/runs/{runId}/artifact": {"GET": a.workflowAPIArtifact},
			"/api/v1/settings/channel-identities":                  {"GET": a.channelIdentities},
			"/api/v1/settings/channel-identities/{id}":             {"PATCH": a.channelIdentityPatch},
			"/api/v1/settings/data-sources":                        {"GET": a.dataSources, "PUT": a.dataSourcePut},
			"/api/v1/settings/source-secrets":                      {"GET": a.sourceSecrets, "PUT": a.sourceSecretPut, "DELETE": a.sourceSecretDelete},
			"/api/v1/settings/install-policy":                      {"GET": a.installPolicyGet, "PATCH": a.installPolicyPatch},
			"/api/v1/settings/skill-learn":                         {"GET": a.skillLearnGet, "PATCH": a.skillLearnPatch},
			"/api/v1/settings/persona":                             {"GET": a.personaGet, "PUT": a.personaPut},
			"/api/v1/settings/source-check":                        {"POST": a.sourceCheck},
			"/api/v1/settings/file-sources":                        {"POST": a.fileSourceUpload},
			"/api/v1/settings/openapi-specs":                       {"GET": a.openAPISpecList, "POST": a.openAPISpecImport},
			"/api/v1/policies":                                     {"GET": a.actionPolicies},
			"/api/v1/onboarding/status":                            {"GET": a.onboardingStatus},
			"/api/v1/onboarding/wizard":                            {"GET": a.onboardingWizard},
			"/api/v1/onboarding/submit":                            {"POST": a.onboardingSubmit},
			"/api/v1/settings/provider/test":                       {"POST": a.settingsProviderTest},
			"/api/v1/settings/provider":                            {"GET": a.settingsProviderGet, "PUT": a.settingsProviderPut},
			"/api/v1/settings/agent":                               {"GET": a.settingsAgentGet, "PUT": a.settingsAgentPut},
			"/api/v1/settings/data-source":                         {"GET": a.settingsDataSourceGet, "PUT": a.settingsDataSourcePut},
			"/api/v1/settings/data-source/test":                    {"POST": a.settingsDataSourceTest},
			"/api/v1/settings/finish":                              {"POST": a.settingsFinish},
			"/api/v1/admin/services":                               {"GET": a.adminServices},
			"/api/v1/admin/overview":                               {"GET": a.adminOverview},
			"/api/v1/admin/graphjin/config":                        {"GET": a.adminGraphjinConfig},
			"/api/v1/admin/graphjin/sources":                       {"GET": a.graphjinSources, "POST": a.graphjinSourceChange},
			"/api/v1/admin/graphjin/tables":                        {"GET": a.graphjinSourceTables},
			"/api/v1/admin/graphjin/operations":                    {"GET": a.graphjinSourceOperations},
			"/api/v1/admin/graphjin/history":                       {"GET": a.graphjinHistory},
			"/api/v1/admin/graphjin/history/{id}":                  {"GET": a.graphjinHistoryVersion},
			"/api/v1/admin/graphjin/history/{id}/restore":          {"POST": a.graphjinHistoryRestore},
			"/api/v1/policies/{policyId}":                          {"GET": a.actionPolicyGet, "PATCH": a.actionPolicyPatch},
			"/api/v1/policies/{policyId}/pack-choice":              {"POST": a.packChoicePost},
			"/api/v1/policies/proposals":                           {"GET": a.policyProposals},
			"/api/v1/policies/proposals/{proposalId}/confirm":      {"POST": a.policyProposalConfirm},
			"/api/v1/policies/proposals/{proposalId}/reject":       {"POST": a.policyProposalReject},
			"/api/v1/admin/team-proposals":                         {"GET": a.teamProposals},
			"/api/v1/admin/team-proposals/{proposalId}/confirm":    {"POST": a.teamProposalConfirm},
			"/api/v1/admin/team-proposals/{proposalId}/reject":     {"POST": a.teamProposalReject},
			"/api/v1/admin/directory":                              {"GET": a.directoryStatus, "POST": a.directorySync},
			"/api/v1/admin/groups":                                 {"GET": a.adminGroups, "POST": a.adminGroupCreate},
			"/api/v1/admin/groups/{groupId}":                       {"GET": a.adminGroup, "PATCH": a.adminGroupPatch, "DELETE": a.adminGroupDelete},
			"/api/v1/admin/groups/{groupId}/members":               {"POST": a.adminGroupMember, "DELETE": a.adminGroupMember},
			"/api/v1/admin/idp-rules":                              {"GET": a.adminIdpRules, "POST": a.adminIdpRuleCreate},
			"/api/v1/admin/idp-rules/{ruleId}":                     {"DELETE": a.adminIdpRuleDelete},
			"/api/v1/admin/items":                                  {"GET": a.adminItems},
			"/api/v1/admin/item-grants":                            {"GET": a.adminItemHolders, "POST": a.adminItemGrant, "DELETE": a.adminItemGrant},
			"/api/v1/admin/data-access":                            {"GET": a.adminDataAccess, "POST": a.adminDataAccessCreate},
			"/api/v1/admin/data-access/settings":                   {"GET": a.adminDataAccessSettings, "PATCH": a.adminDataAccessSettingsPatch},
			"/api/v1/admin/data-access/tables":                     {"GET": a.adminDataAccessTables},
			"/api/v1/admin/data-access/{ruleId}":                   {"DELETE": a.adminDataAccessDelete},
			"/api/v1/admin/users":                                  {"GET": a.adminUsers, "POST": a.adminUserCreate},
			"/api/v1/admin/users/{userId}":                         {"PATCH": a.adminUserPatch},
			"/api/v1/admin/users/{userId}/access":                  {"GET": a.adminUserAccess},
			"/api/v1/admin/change-password":                        {"GET": a.passwordChanged, "POST": a.changePassword},
			"/api/v1/admin/devices":                                {"GET": a.adminDevices},
			"/api/v1/admin/devices/{deviceId}":                     {"DELETE": a.adminDeviceRevoke},
			"/api/v1/admin/signin/status":                          {"GET": a.adminSigninStatus},
			"/api/v1/admin/signin/provider":                        {"POST": a.adminSigninProvider},
			"/api/v1/admin/signin/email-provider":                  {"POST": a.adminSigninEmailProvider},
			"/api/v1/admin/signin/test":                            {"POST": a.adminSigninTest},
			"/api/v1/admin/public-url":                             {"GET": a.adminPublicURL, "PUT": a.adminPublicURLSave},
			"/api/v1/admin/channels/settings":                      {"GET": a.adminChannelSettings, "POST": a.adminChannelSettings},
			"/api/v1/admin/channels/replies":                       {"GET": a.channelRepliesGet, "PUT": a.channelRepliesPut},
			"/api/v1/admin/release-notice":                         {"GET": a.adminReleaseNotice},
			"/api/v1/admin/release-notice/dismiss":                 {"POST": a.adminReleaseNoticeDismiss},
			"/api/v1/admin/diagnosis":                              {"POST": a.adminDiagnosis},
			"/api/v1/admin/spend":                                  {"GET": a.adminSpend, "PUT": a.adminSpendSave},
			"/api/v1/admin/spend/alerts/{alertId}":                 {"DELETE": a.adminSpendAlertAck},
			"/api/v1/admin/spend/workflows/{workflowId}":           {"PUT": a.adminWorkflowSpend, "DELETE": a.adminWorkflowSpend},
			"/api/v1/admin/workflow-api-limits":                    {"GET": a.adminWorkflowAPILimits, "PUT": a.adminWorkflowAPILimitsSave},
			"/api/v1/admin/models":                                 {"GET": a.adminModels, "POST": a.adminModelSave},
			"/api/v1/admin/models/{modelId}":                       {"PUT": a.adminModelSave, "DELETE": a.adminModelDelete},
			"/api/v1/admin/model-routes":                           {"PUT": a.adminModelRoute},
			"/api/v1/admin/packs":                                  {"GET": a.adminPacks},
			"/api/v1/admin/packs/upload":                           {"POST": a.adminPackUpload},
			"/api/v1/admin/packs/{packId}/{action}":                {"GET": a.adminPackRead, "POST": a.adminPackWrite},
			"/api/v1/admin/packs/{packId}/controls":                {"GET": a.adminPackControls, "POST": a.adminPackControls},
			"/api/v1/admin/reckon-webhooks":                        {"GET": a.adminCompatWebhooks, "POST": a.adminCompatWebhookImport},
			"/api/v1/admin/reckon-webhooks/{reckonWorkflowId}":     {"DELETE": a.adminCompatWebhookRemove},
			"/api/v1/bots":                                         {"GET": a.bots, "POST": a.botCreate},
			"/api/v1/bots/{botId}":                                 {"GET": a.botDetail, "PATCH": a.botPatch, "DELETE": a.botDelete},
			"/api/v1/bots/{botId}/routines/{workflowId}":           {"GET": a.botRoutineRunsPage, "PATCH": a.botRoutineEnable},
			"/api/v1/bots/{botId}/schedules/{routineId}":           {"PATCH": a.botTimedPatch, "DELETE": a.botTimedDelete},
			"/api/v1/bots/{botId}/goals/{goalId}":                  {"PATCH": a.botGoalPatch, "DELETE": a.botGoalDelete},
			"/api/v1/bots/{botId}/authority/{requestId}":           {"GET": a.botAuthority, "POST": a.botAuthority},
			"/api/v1/bots/{botId}/memories/{memoryId}":             {"DELETE": a.botMemoryDelete},
			"/api/v1/bots/{botId}/files":                           {"GET": a.botFiles},
			"/api/v1/bots/{botId}/computer-files/{path}":           {"GET": a.botComputerFile},
			"/api/v1/group-chats":                                  {"GET": a.groupChats, "POST": a.groupChatCreate},
			"/api/v1/group-chats/{threadId}":                       {"GET": a.groupChatDetail, "DELETE": a.groupChatDelete},
			"/api/v1/group-chats/{threadId}/messages":              {"POST": a.groupChatMessage},
			"/api/v1/group-chats/{threadId}/files":                 {"GET": a.groupChatFiles},
			"/api/v1/bots/thread/{threadId}":                       {"GET": a.botByThread},
			"/api/v1/bots/thread/{threadId}/seen":                  {"POST": a.botSeen},
			"/api/v1/integrations/list":                            {"GET": a.integrationsList},
			"/api/v1/integrations/disconnect/{plugin}":             {"POST": a.integrationDisconnect},
			"/api/v1/integrations/connect/{plugin}/start":          {"GET": a.integrationConnectStart},
			"/api/v1/integrations/connect/{plugin}/callback":       {"GET": a.integrationConnectCallback},
			"/api/v1/pack-accounts/{packId}/{connectionKey}": {"GET": a.packOAuthStatus, "POST": a.packOAuthConfigure,
				"DELETE": a.packOAuthDisconnect},
			"/api/v1/pack-accounts/{packId}/{connectionKey}/start":    {"POST": a.packOAuthStart},
			"/api/v1/pack-accounts/{packId}/{connectionKey}/callback": {"GET": a.packOAuthCallback},

			"/api/v1/work/threads/{threadId}/messages/{messageId}/reaction": {"PUT": a.messageReaction, "DELETE": a.messageReaction},
		}
	})
	return a.routes
}

// Handler returns the Go handler for the request, or nil to pass it to Node.
// A method with a nil handler in the table stays with Node.
func (a *API) Handler(r *http.Request) http.HandlerFunc {
	if a == nil {
		return nil
	}
	methods, ok := a.table()[APIV1Path(r.URL.Path)]
	if !ok {
		methods = a.templateMatch(r)
		if methods == nil {
			return nil
		}
	}
	method := r.Method
	if method == http.MethodHead {
		method = http.MethodGet
	}
	if h, ok := methods[method]; ok {
		return h
	}
	return func(w http.ResponseWriter, r *http.Request) {
		allow := make([]string, 0, len(methods))
		for m := range methods {
			allow = append(allow, m)
		}
		sort.Strings(allow)
		w.Header().Set("Allow", strings.Join(allow, ", "))
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// templateMatch finds a route with {name} segments and sets the path values,
// decoded per segment.
func (a *API) templateMatch(r *http.Request) map[string]http.HandlerFunc {
	table := a.table()
	route, values := matchTemplate(func(yield func(string) bool) {
		for route := range table {
			if !yield(route) {
				return
			}
		}
	}, r)
	if route == "" {
		return nil
	}
	for k, v := range values {
		r.SetPathValue(k, v)
	}
	return table[route]
}

// matchedRoute is the route of GoRoutes that the router picks for r, or "".
func matchedRoute(r *http.Request) string {
	if p := APIV1Path(r.URL.Path); GoRoutes[p] != nil {
		return p
	}
	route, _ := matchTemplate(maps.Keys(GoRoutes), r)
	return route
}

// matchTemplate finds the route with {name} segments that the escaped path
// of r matches, and its values, decoded per segment. A route with more
// fixed segments wins. Between routes with as many fixed segments, the route
// whose first fixed segment comes earlier wins, then the route text in sort
// order.
func matchTemplate(routes iter.Seq[string], r *http.Request) (string, map[string]string) {
	got := strings.Split(APIV1Path(r.URL.EscapedPath()), "/")
	var bestValues map[string]string
	bestFixed, bestShape, bestRoute := -1, "", ""
	for route := range routes {
		if !strings.Contains(route, "{") {
			continue
		}
		want := strings.Split(route, "/")
		if len(want) != len(got) && !(catchAll[route] && len(got) > len(want)) {
			continue
		}
		values := map[string]string{}
		matched := true
		for i, seg := range want {
			if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
				rest := got[i : i+1]
				if catchAll[route] && i == len(want)-1 {
					rest = got[i:]
				}
				decoded := make([]string, len(rest))
				for j, raw := range rest {
					v, err := url.PathUnescape(raw)
					if err != nil || v == "" {
						matched = false
						break
					}
					decoded[j] = v
				}
				if !matched {
					break
				}
				values[seg[1:len(seg)-1]] = strings.Join(decoded, "/")
			} else if seg != got[i] {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		fixed, shape := len(want)-strings.Count(route, "{"), routeShape(want)
		if fixed > bestFixed || fixed == bestFixed && (shape > bestShape || shape == bestShape && route < bestRoute) {
			bestValues, bestFixed, bestShape, bestRoute = values, fixed, shape, route
		}
	}
	return bestRoute, bestValues
}

// routeShape marks each segment: "1" for a fixed one, "0" for a {name}.
func routeShape(segments []string) string {
	var b strings.Builder
	for _, seg := range segments {
		if strings.HasPrefix(seg, "{") {
			b.WriteByte('0')
		} else {
			b.WriteByte('1')
		}
	}
	return b.String()
}

func sendJSON(w http.ResponseWriter, status int, body any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(bytes.TrimRight(buf.Bytes(), "\n"))
}

func sendError(w http.ResponseWriter, status int, message string) {
	sendJSON(w, status, map[string]string{"error": message})
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	sendError(w, http.StatusInternalServerError, "internal server error")
}

const maxBody = 1 << 20

// readBody parses a JSON body as Node's `request.json().catch(...)` does:
// a body that is not JSON gives ok false.
func readBody(r *http.Request) (any, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
	if err != nil {
		return nil, false
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil, false
	}
	return v, true
}

func field(body any, name string) (any, bool) {
	m, ok := body.(map[string]any)
	if !ok {
		return nil, false
	}
	v, ok := m[name]
	return v, ok
}

func (a *API) configuredPublicURL() string {
	configured := a.PublicURL
	if configured == "" {
		configured = os.Getenv("OPENNEKO_PUBLIC_URL")
	}
	return strings.TrimRight(strings.TrimSpace(configured), "/")
}

func (a *API) publicURL(ctx context.Context) string {
	if saved, _ := storedPublicURL(ctx, a.DB); saved != "" {
		return saved
	}
	if normalized, ok := normalizePublicURL(a.configuredPublicURL()); ok {
		return normalized
	}
	return ""
}

// appURL is the address people open the app at. OPENNEKO_APP_URL sets it when
// that differs from the public URL that API callers, webhooks and OAuth
// providers use; otherwise it is the public URL. Sign-in links, the cookie
// Secure flag, passkeys and device sign-in follow it.
func (a *API) appURL(ctx context.Context) string {
	if u, ok := a.configuredAppURL(); ok {
		return u
	}
	return a.publicURL(ctx)
}

func (a *API) appBaseURL(r *http.Request) string {
	if u, ok := a.configuredAppURL(); ok {
		return u
	}
	return a.publicBaseURL(r)
}

func (a *API) configuredAppURL() (string, bool) {
	configured := a.AppURL
	if configured == "" {
		configured = os.Getenv("OPENNEKO_APP_URL")
	}
	if strings.TrimSpace(configured) == "" {
		return "", false
	}
	return normalizePublicURL(configured)
}

func (a *API) publicBaseURL(r *http.Request) string {
	return requestBaseURL(r.Context(), a.DB, a.PublicURL, r)
}

var errNoOrg = errors.New("organization not found")
