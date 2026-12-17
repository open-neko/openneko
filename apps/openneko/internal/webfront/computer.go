package webfront

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The computer is a service beside OpenNeko: one Linux desktop with a
// browser for each person. recipes/computer is its first implementation.
// A bot works on the computer of its person. The server agent has no
// computer. The computer gets no secret of OpenNeko.

const (
	computerTextPart         = 9000
	computerElementsMaxChars = 6000
	computerFileMaxChars     = 200000
	computerHoldFor          = 20 * time.Second
)

type computerPage struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	// Page is one part of the text of the page, then the elements that a
	// bot can use, each with a ref.
	Page     string `json:"page"`
	Text     string `json:"text,omitempty"`
	Elements string `json:"elements,omitempty"`
}

// compose puts one part of the text and the elements in Page.
func (p *computerPage) compose(part int) {
	text := []rune(p.Text)
	parts := (len(text) + computerTextPart - 1) / computerTextPart
	if parts < 1 {
		parts = 1
	}
	if part < 1 {
		part = 1
	}
	if part > parts {
		part = parts
	}
	out := string(text[(part-1)*computerTextPart : min(part*computerTextPart, len(text))])
	if parts > 1 {
		out += fmt.Sprintf("\n(This is part %d of %d of the text of the page. mcp_neko_bot_look_at_page with part reads another part.)", part, parts)
	}
	elements := p.Elements
	if len(elements) > computerElementsMaxChars {
		elements = elements[:strings.LastIndex(elements[:computerElementsMaxChars], "\n")+1] + "(The page has more elements than this list holds.)"
	}
	if elements != "" {
		out += "\n\nElements that you can use:\n" + elements
	}
	p.Page, p.Text, p.Elements = strings.TrimSpace(out), "", ""
}

type computerState struct {
	State string `json:"state"`
	URL   string `json:"url"`
	Title string `json:"title"`
}

// computerOn is true when the install names a computer service.
func (a *API) computerOn() bool { return strings.TrimSpace(a.ComputerURL) != "" }

// computerID names the computer of one person to the service.
func computerID(orgID, userID string) string {
	sum := sha256.Sum256([]byte(orgID + "\x00" + userID))
	return hex.EncodeToString(sum[:16])
}

var computerHTTP = &http.Client{Timeout: 90 * time.Second}

// computerCall sends one request to the computer of a person. A refusal of
// the service comes back as a doorRefusal, so a bot reads it as a tool error.
func (a *API) computerCall(ctx context.Context, method, id, path string, body any) (*http.Response, error) {
	var in io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		in = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.ComputerURL, "/")+"/v1/computers/"+id+path, in)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.ComputerKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := computerHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("computer service: %w", err)
	}
	if res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	var fail struct {
		Error string `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	_ = json.Unmarshal(raw, &fail)
	if res.StatusCode >= 400 && res.StatusCode < 500 && res.StatusCode != http.StatusUnauthorized && fail.Error != "" {
		return nil, doorRefusal(fail.Error)
	}
	return nil, fmt.Errorf("computer service: %s %s: %d %s", method, path, res.StatusCode, fail.Error)
}

func (a *API) computerJSON(ctx context.Context, method, id, path string, body, out any) error {
	res, err := a.computerCall(ctx, method, id, path, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
}

// A person who takes over holds the computer: the tools of their bots wait.
// The live view renews the hold while it is open. The hold is a row, so
// each process of the server sees it.
func (a *API) computerHeld(ctx context.Context, orgID, userID string) bool {
	var held bool
	_ = a.DB.QueryRow(ctx, `select exists (select 1 from user_computer_hold
		where org_id = $1 and user_id = $2 and held_until > now())`, orgID, userID).Scan(&held)
	return held
}

func (a *API) computerHold(ctx context.Context, orgID, userID string, held bool) error {
	var err error
	if held {
		_, err = a.DB.Exec(ctx, `insert into user_computer_hold (org_id, user_id, held_until)
			values ($1, $2, now() + make_interval(secs => $3))
			on conflict (org_id, user_id) do update set held_until = excluded.held_until`, orgID, userID, computerHoldFor.Seconds())
	} else {
		_, err = a.DB.Exec(ctx, `delete from user_computer_hold where org_id = $1 and user_id = $2`, orgID, userID)
	}
	return err
}

// computerRenew keeps a live hold; it does not bring back a hold that ended.
func (a *API) computerRenew(ctx context.Context, orgID, userID string) bool {
	tag, err := a.DB.Exec(ctx, `update user_computer_hold set held_until = now() + make_interval(secs => $3)
		where org_id = $1 and user_id = $2 and held_until > now()`, orgID, userID, computerHoldFor.Seconds())
	return err == nil && tag.RowsAffected() == 1
}

func (a *API) computerAct(ctx context.Context, orgID, userID, id string, act map[string]any) (computerPage, error) {
	var page computerPage
	if a.computerHeld(ctx, orgID, userID) {
		return page, doorRefusal("your person holds the computer now; tell them that you wait, and end the turn")
	}
	part, _ := act["part"].(int)
	delete(act, "part")
	err := a.computerJSON(ctx, http.MethodPost, id, "/act", act, &page)
	page.compose(part)
	if err == nil {
		a.notifyPerson(ctx, orgID, userID, "computer")
	}
	return page, err
}

func computerPassword() (string, error) {
	const letters = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	out := make([]byte, 20)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(letters))))
		if err != nil {
			return "", err
		}
		out[i] = letters[n.Int64()]
	}
	return string(out[:5]) + "-" + string(out[5:10]) + "-" + string(out[10:15]) + "-" + string(out[15:]) + "!7", nil
}

// botComputerTools are the tools of a bot for the computer of its person and
// for the person's saved logins. A bot gets them only when the install has a
// computer service.
func (a *API) botComputerTools(in agentCoreInput) []toolDef {
	if !a.computerOn() {
		return nil
	}
	orgID := in.OrgID
	const result = " The result's content[0] is JSON text; read it with JSON.parse."
	const pageResult = " The result holds the url, the title and the page as text; each element that you can use has a ref." + result
	person := func(ctx context.Context) (userID, id string, err error) {
		act, err := a.runEntitlement(ctx, orgID, in.Bot.Actor, "")
		if err != nil {
			return "", "", err
		}
		if act.UserID == "" {
			return "", "", doorRefusal("this bot has no person")
		}
		return act.UserID, computerID(orgID, act.UserID), nil
	}
	act := func(build func(args *jsObj) (map[string]any, error)) func(ctx context.Context, args *jsObj) (toolResult, error) {
		return func(ctx context.Context, args *jsObj) (toolResult, error) {
			userID, id, err := person(ctx)
			if err != nil {
				return botJSON(nil, err)
			}
			body, err := build(args)
			if err != nil {
				return botJSON(nil, err)
			}
			in.Bot.browsed.Store(true)
			return botJSON(a.computerAct(ctx, orgID, userID, id, body))
		}
	}
	file := func(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
		_, id, err := person(ctx)
		if err != nil {
			return nil, err
		}
		path = strings.TrimLeft(strings.TrimSpace(path), "/")
		if path == "" || strings.Contains(path, "..") || len(path) > 300 {
			return nil, doorRefusal("path names a file in your workspace folder, for example trackers/orders.md")
		}
		req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.ComputerURL, "/")+"/v1/computers/"+id+"/files/"+
			(&url.URL{Path: path}).EscapedPath(), body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+a.ComputerKey)
		res, err := computerHTTP.Do(req)
		if err != nil {
			return nil, fmt.Errorf("computer service: %w", err)
		}
		if res.StatusCode == http.StatusNotFound {
			res.Body.Close()
			return nil, doorRefusal("no such file")
		}
		if res.StatusCode >= 300 {
			res.Body.Close()
			return nil, fmt.Errorf("computer service: file %s: %d", method, res.StatusCode)
		}
		return res, nil
	}
	// request shows the person a form that saves values to their vault.
	request := func(ctx context.Context, rawSite, kind, name string, fields []vaultField) (toolResult, error) {
		userID, _, err := person(ctx)
		if err != nil {
			return botJSON(nil, err)
		}
		site := vaultSite(rawSite)
		if site == "" {
			return botJSON(nil, doorRefusal("site is the address of the site"))
		}
		if in.Emit == nil {
			return botJSON(nil, doorRefusal("this turn has no chat that can show a form"))
		}
		if err := in.Emit(ctx, jsObjOf("type", "secret_request", "kind", kind, "site", site, "name", name,
			"fields", jsFromGo(fields), "user_id", userID)); err != nil {
			return toolResult{}, err
		}
		names := make([]string, len(fields))
		for i, f := range fields {
			names[i] = f.Name
		}
		return botJSON(map[string]any{"shown": true, "site": site, "fields": names}, nil)
	}
	return []toolDef{
		{server: "neko_bot", name: "open_page",
			description: "Open a web address in the browser of your computer." + pageResult,
			props:       []toolProp{strProp("url", 1, 2000, true)},
			call: act(func(args *jsObj) (map[string]any, error) {
				u, err := url.Parse(jsTrim(stringArg(args, "url")))
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					return nil, doorRefusal("url must start with https:// or http://")
				}
				return map[string]any{"kind": "open", "url": u.String()}, nil
			})},
		{server: "neko_bot", name: "look_at_page",
			description: "Read the page that the browser of your computer shows now. A long page comes in parts; part picks one." + pageResult,
			props:       []toolProp{strProp("part", 0, 3, false)},
			call: act(func(args *jsObj) (map[string]any, error) {
				part, _ := strconv.Atoi(jsTrim(stringArg(args, "part")))
				return map[string]any{"kind": "look", "part": part}, nil
			})},
		{server: "neko_bot", name: "click_element",
			description: "Click one element of the page, by its ref." + pageResult,
			props:       []toolProp{strProp("ref", 1, 64, true)},
			call: act(func(args *jsObj) (map[string]any, error) {
				return map[string]any{"kind": "click", "ref": jsTrim(stringArg(args, "ref"))}, nil
			})},
		{server: "neko_bot", name: "type_text",
			description: "Type text into one field of the page, by its ref. The text replaces what the field holds." + pageResult,
			props:       []toolProp{strProp("ref", 1, 64, true), strProp("text", 0, 4000, true)},
			call: act(func(args *jsObj) (map[string]any, error) {
				return map[string]any{"kind": "type", "ref": jsTrim(stringArg(args, "ref")), "text": stringArg(args, "text")}, nil
			})},
		{server: "neko_bot", name: "press_key",
			description: "Press one key in the browser, for example Enter, Tab, Escape, PageDown, PageUp or BackSpace." + pageResult,
			props:       []toolProp{strProp("key", 1, 32, true)},
			call: act(func(args *jsObj) (map[string]any, error) {
				return map[string]any{"kind": "key", "key": jsTrim(stringArg(args, "key"))}, nil
			})},
		{server: "neko_bot", name: "save_screenshot",
			description: "Save one picture of the screen. The person gets it with your answer." + result,
			props:       []toolProp{strProp("name", 1, 60, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				_, id, err := person(ctx)
				if err != nil {
					return botJSON(nil, err)
				}
				res, err := a.computerCall(ctx, http.MethodGet, id, "/screen", nil)
				if err != nil {
					return botJSON(nil, err)
				}
				defer res.Body.Close()
				picture, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
				if err != nil {
					return botJSON(nil, err)
				}
				file, err := saveRunPicture(in.Workspace.ArtifactRoot, stringArg(args, "name"), picture)
				if err != nil {
					return botJSON(nil, err)
				}
				return botJSON(map[string]any{"saved": file}, nil)
			}},
		{server: "neko_bot", name: "list_files",
			description: "List the files of your workspace folder on your computer." + result,
			call: func(ctx context.Context, _ *jsObj) (toolResult, error) {
				_, id, err := person(ctx)
				if err != nil {
					return botJSON(nil, err)
				}
				var out struct {
					Files []map[string]any `json:"files"`
				}
				err = a.computerJSON(ctx, http.MethodGet, id, "/files", nil, &out)
				return botJSON(map[string]any{"files": out.Files}, err)
			}},
		{server: "neko_bot", name: "read_file",
			description: "Read one text file of your workspace folder." + result,
			props:       []toolProp{strProp("path", 1, 300, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				res, err := file(ctx, http.MethodGet, stringArg(args, "path"), nil)
				if err != nil {
					return botJSON(nil, err)
				}
				defer res.Body.Close()
				raw, err := io.ReadAll(io.LimitReader(res.Body, computerFileMaxChars+1))
				out := map[string]any{"content": strings.ToValidUTF8(string(raw[:min(len(raw), computerFileMaxChars)]), "")}
				if len(raw) > computerFileMaxChars {
					out["cut"] = true
				}
				return botJSON(out, err)
			}},
		{server: "neko_bot", name: "write_file",
			description: "Write one text file of your workspace folder. The content replaces the file. Set add to end to add the content to the end of the file." + result,
			props: []toolProp{strProp("path", 1, 300, true), strProp("content", 0, computerFileMaxChars, true),
				{name: "add", typ: "string", enum: []string{"replace", "end"}}},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				method := http.MethodPut
				if stringArg(args, "add") == "end" {
					method = http.MethodPost
				}
				path := strings.TrimLeft(strings.TrimSpace(stringArg(args, "path")), "/")
				res, err := file(ctx, method, path, strings.NewReader(stringArg(args, "content")))
				if err != nil {
					return botJSON(nil, err)
				}
				res.Body.Close()
				if err := a.recordBotFile(ctx, orgID, in.Bot.BotID, path, "wrote", time.Now()); err != nil {
					return botJSON(nil, err)
				}
				return botJSON(map[string]any{"saved": true}, nil)
			}},
		{server: "neko_bot", name: "list_logins",
			description: "List the logins and the other secrets that your person saved for you: each has a login_id, a site and a name, and a secret that is not a login has its field names. No tool shows a secret value." + result,
			call: func(ctx context.Context, _ *jsObj) (toolResult, error) {
				userID, _, err := person(ctx)
				if err != nil {
					return botJSON(nil, err)
				}
				list, err := a.vaultList(ctx, orgID, userID)
				out := make([]map[string]any, len(list))
				for i, it := range list {
					out[i] = map[string]any{"login_id": it.ID, "site": it.Site, "login": it.Login}
					if len(it.Fields) > 0 {
						names := make([]string, len(it.Fields))
						for j, f := range it.Fields {
							names[j] = f.Name
						}
						out[i] = map[string]any{"login_id": it.ID, "site": it.Site, "name": it.Login, "fields": names}
					}
				}
				return botJSON(map[string]any{"logins": out}, err)
			}},
		{server: "neko_bot", name: "fill_login",
			description: "Fill a saved login into the page that the browser shows: the login name into the field name_ref and the password into the field password_ref. Send only the refs that the page has." + pageResult,
			props:       []toolProp{strProp("login_id", 1, 64, true), strProp("name_ref", 0, 64, false), strProp("password_ref", 0, 64, false)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				userID, id, err := person(ctx)
				if err != nil {
					return botJSON(nil, err)
				}
				itemID, nameRef, passRef := jsTrim(stringArg(args, "login_id")), jsTrim(stringArg(args, "name_ref")), jsTrim(stringArg(args, "password_ref"))
				if !isUUID(itemID) || (nameRef == "" && passRef == "") {
					return botJSON(nil, doorRefusal("send a login_id from list_logins and name_ref or password_ref"))
				}
				site, login, secret, err := a.vaultSecret(ctx, orgID, userID, itemID)
				if errors.Is(err, pgx.ErrNoRows) {
					return botJSON(nil, doorRefusal("no such login; read the list with list_logins"))
				}
				if err != nil {
					return toolResult{}, err
				}
				now, err := a.computerAct(ctx, orgID, userID, id, map[string]any{"kind": "look"})
				if err != nil {
					return botJSON(nil, err)
				}
				at, _ := url.Parse(now.URL)
				if at == nil || at.Scheme != "https" && !isLoopbackHost(at.Hostname()) || !vaultSiteCovers(site, at.Hostname()) {
					return botJSON(nil, doorRefusal("the browser shows another site than "+site+"; open the sign-in page of "+site+" first"))
				}
				page := now
				if nameRef != "" {
					if page, err = a.computerAct(ctx, orgID, userID, id, map[string]any{"kind": "type", "ref": nameRef, "text": login}); err != nil {
						return botJSON(nil, err)
					}
				}
				if passRef != "" {
					if page, err = a.computerAct(ctx, orgID, userID, id, map[string]any{"kind": "type", "ref": passRef, "text": secret, "secret": true}); err != nil {
						return botJSON(nil, err)
					}
				}
				page.Page = strings.ReplaceAll(page.Page, secret, "••••••••")
				return botJSON(page, nil)
			}},
		{server: "neko_bot", name: "make_login",
			description: "Make a new login for a site where your person asked you to open an account: the server makes a strong password and saves it. Then fill it into the sign-up page with fill_login." + result,
			props:       []toolProp{strProp("site", 1, 253, true), strProp("login", 1, vaultMaxLoginChars, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				userID, _, err := person(ctx)
				if err != nil {
					return botJSON(nil, err)
				}
				site, login := vaultSite(stringArg(args, "site")), jsTrim(stringArg(args, "login"))
				if site == "" || login == "" {
					return botJSON(nil, doorRefusal("site is the address of the site and login is the login name"))
				}
				var taken bool
				if err := a.DB.QueryRow(ctx, `select exists (select 1 from user_vault_item where org_id = $1 and user_id = $2 and site = $3
					and lower(login) = lower($4))`, orgID, userID, site, login).Scan(&taken); err != nil {
					return toolResult{}, err
				}
				if taken {
					return botJSON(nil, doorRefusal("your person has a saved login with that name for "+site+"; use it with fill_login"))
				}
				secret, err := computerPassword()
				if err != nil {
					return toolResult{}, err
				}
				it, err := a.vaultSave(ctx, orgID, userID, site, login, secret)
				if errors.Is(err, errVaultFull) {
					return botJSON(nil, doorRefusal("the vault of your person is full"))
				}
				return botJSON(map[string]any{"login_id": it.ID, "site": it.Site, "login": it.Login}, err)
			}},
		{server: "neko_bot", name: "fill_secret",
			description: "Type one field of a saved secret into the element ref of the page that the browser shows. The page must be on the site of the secret." + pageResult,
			props:       []toolProp{strProp("login_id", 1, 64, true), strProp("field", 1, 64, true), strProp("ref", 1, 64, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				userID, id, err := person(ctx)
				if err != nil {
					return botJSON(nil, err)
				}
				itemID, ref := jsTrim(stringArg(args, "login_id")), jsTrim(stringArg(args, "ref"))
				if !isUUID(itemID) || ref == "" {
					return botJSON(nil, doorRefusal("send a login_id from list_logins, one of its fields and a ref of the page"))
				}
				site, value, secret, err := a.vaultValue(ctx, orgID, userID, itemID, jsTrim(stringArg(args, "field")))
				if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, errVaultField) {
					return botJSON(nil, doorRefusal("no such secret or field; read the list with list_logins"))
				}
				if err != nil {
					return toolResult{}, err
				}
				now, err := a.computerAct(ctx, orgID, userID, id, map[string]any{"kind": "look"})
				if err != nil {
					return botJSON(nil, err)
				}
				at, _ := url.Parse(now.URL)
				if at == nil || at.Scheme != "https" && !isLoopbackHost(at.Hostname()) || !vaultSiteCovers(site, at.Hostname()) {
					return botJSON(nil, doorRefusal("the browser shows another site than "+site+"; open the page of "+site+" first"))
				}
				page, err := a.computerAct(ctx, orgID, userID, id, map[string]any{"kind": "type", "ref": ref, "text": value, "secret": secret})
				if err != nil {
					return botJSON(nil, err)
				}
				if secret {
					page.Page = strings.ReplaceAll(page.Page, value, "••••••••")
				}
				return botJSON(page, nil)
			}},
		{server: "neko_bot", name: "request_login",
			description: "Show your person a form in this chat to save a login for a site. The password goes from the form to the vault and you never see it. Your person tells you when the login is saved." + result,
			props:       []toolProp{strProp("site", 1, 253, true), strProp("login", 0, vaultMaxLoginChars, false)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				login := jsTrim(stringArg(args, "login"))
				return request(ctx, stringArg(args, "site"), "login", login, []vaultField{
					{Name: "login", Label: "Login name", Value: login}, {Name: "password", Label: "Password", Secret: true}})
			}},
		{server: "neko_bot", name: "request_secret",
			description: "Show your person a form in this chat to save a secret that is not a login, such as an API key or a payment card, for use on one site. name is the name of the secret. secret_fields and plain_fields are the labels of its fields, with a comma between labels. The values go from the form to the vault and you never see them. Your person tells you when the secret is saved." + result,
			props: []toolProp{strProp("site", 1, 253, true), strProp("name", 1, vaultMaxLoginChars, true),
				strProp("secret_fields", 1, 600, true), strProp("plain_fields", 0, 600, false)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				fields := vaultFields(strings.Split(stringArg(args, "secret_fields"), ","), strings.Split(stringArg(args, "plain_fields"), ","))
				name := jsTrim(stringArg(args, "name"))
				if name == "" || len(fields) == 0 || len(fields) > vaultMaxFields {
					return botJSON(nil, doorRefusal(fmt.Sprintf("send a name and 1 to %d field labels", vaultMaxFields)))
				}
				return request(ctx, stringArg(args, "site"), "secret", name, fields)
			}},
	}
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// computerInfo is GET /api/v1/my/computer.
func (a *API) computerInfo(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.personUser(w, r)
	if !ok {
		return
	}
	if !a.computerOn() {
		sendJSON(w, http.StatusOK, map[string]any{"available": false, "state": "none", "url": "", "title": "", "held": false})
		return
	}
	id := computerID(orgID, userID)
	var st computerState
	if err := a.computerJSON(r.Context(), http.MethodGet, id, "", nil, &st); err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"available": true, "state": st.State, "url": st.URL, "title": st.Title, "held": a.computerHeld(r.Context(), orgID, userID)})
}

// computerSet is PATCH /api/v1/my/computer: wake it or let it sleep, and
// take it over or give it back.
func (a *API) computerSet(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.personUser(w, r)
	if !ok {
		return
	}
	if !a.computerOn() {
		sendError(w, http.StatusNotFound, "This install has no computer.")
		return
	}
	id := computerID(orgID, userID)
	body, _ := readBody(r)
	if v, has := field(body, "awake"); has {
		awake, isBool := v.(bool)
		if !isBool {
			sendError(w, http.StatusBadRequest, "Send awake as true or false.")
			return
		}
		if err := a.computerJSON(r.Context(), http.MethodPost, id, pick(awake, "/wake", "/sleep"), nil, nil); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	if v, has := field(body, "held"); has {
		held, isBool := v.(bool)
		if !isBool {
			sendError(w, http.StatusBadRequest, "Send held as true or false.")
			return
		}
		if err := a.computerHold(r.Context(), orgID, userID, held); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	a.notifyPerson(r.Context(), orgID, userID, "computer")
	a.computerInfo(w, r)
}

// computerScreen is GET /api/v1/my/computer/screen: one picture of the
// screen.
func (a *API) computerScreen(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.personUser(w, r)
	if !ok {
		return
	}
	if !a.computerOn() {
		sendError(w, http.StatusNotFound, "This install has no computer.")
		return
	}
	id := computerID(orgID, userID)
	res, err := a.computerCall(r.Context(), http.MethodGet, id, "/screen", nil)
	var refusal doorRefusal
	if errors.As(err, &refusal) {
		sendError(w, http.StatusConflict, string(refusal))
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer res.Body.Close()
	a.computerRenew(r.Context(), orgID, userID)
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, io.LimitReader(res.Body, 8<<20))
}

var computerStreamHTTP = &http.Client{}

// computerScreenStream is GET /api/v1/my/computer/screen/stream: the screen
// as a multipart stream that sends a new JPEG part when the screen changes.
// A view that holds the computer keeps the hold while its stream is open.
func (a *API) computerScreenStream(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.personUser(w, r)
	if !ok {
		return
	}
	if !a.computerOn() {
		sendError(w, http.StatusNotFound, "This install has no computer.")
		return
	}
	ctx := r.Context()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(a.ComputerURL, "/")+"/v1/computers/"+computerID(orgID, userID)+"/screen/stream", nil)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	req.Header.Set("Authorization", "Bearer "+a.ComputerKey)
	res, err := computerStreamHTTP.Do(req)
	if err != nil {
		a.fail(w, r, fmt.Errorf("computer service: %w", err))
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		sendError(w, http.StatusConflict, "The computer sleeps.")
		return
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		tick := time.NewTicker(computerHoldFor / 4)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				a.computerRenew(context.WithoutCancel(ctx), orgID, userID)
			}
		}
	}()
	w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	buf := make([]byte, 64<<10)
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil || rc.Flush() != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// computerInput is POST /api/v1/my/computer/input: one click, text or key of
// a person who holds the computer.
func (a *API) computerInput(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.personUser(w, r)
	if !ok {
		return
	}
	if !a.computerOn() {
		sendError(w, http.StatusNotFound, "This install has no computer.")
		return
	}
	id := computerID(orgID, userID)
	if !a.computerRenew(r.Context(), orgID, userID) {
		sendError(w, http.StatusConflict, "Take over the computer first.")
		return
	}
	body, _ := readBody(r)
	in, _ := body.(map[string]any)
	kind, _ := in["kind"].(string)
	out := map[string]any{"kind": kind}
	switch kind {
	case "click", "scroll":
		x, okX := in["x"].(float64)
		y, okY := in["y"].(float64)
		if !okX || !okY || x < 0 || y < 0 || x > 1 || y > 1 {
			sendError(w, http.StatusBadRequest, "Send x and y as parts of the screen, from 0 to 1.")
			return
		}
		out["x"], out["y"] = x, y
		if kind == "scroll" {
			dy, _ := in["dy"].(float64)
			out["dy"] = dy
		}
	case "text":
		text, _ := in["text"].(string)
		if text == "" || len(text) > 2000 {
			sendError(w, http.StatusBadRequest, "Send the text.")
			return
		}
		out["text"] = text
	case "key":
		key, _ := in["key"].(string)
		if key == "" || len(key) > 32 {
			sendError(w, http.StatusBadRequest, "Send the key.")
			return
		}
		out["key"] = key
	default:
		sendError(w, http.StatusBadRequest, "kind is click, scroll, text or key.")
		return
	}
	err := a.computerJSON(r.Context(), http.MethodPost, id, "/input", out, nil)
	var refusal doorRefusal
	if errors.As(err, &refusal) {
		sendError(w, http.StatusConflict, string(refusal))
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
}

var pictureNameChar = regexp.MustCompile(`[^\p{L}\p{N}]+`)

// saveRunPicture writes a JPEG into the artifacts folder of a run under a
// name that no other file of the run has.
func saveRunPicture(dir, name string, picture []byte) (string, error) {
	if dir == "" {
		return "", errors.New("this turn has no folder for files")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := strings.Trim(pictureNameChar.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if base == "" {
		base = "screenshot"
	}
	for n := 1; ; n++ {
		file := base + ".jpg"
		if n > 1 {
			file = fmt.Sprintf("%s-%d.jpg", base, n)
		}
		f, err := os.OpenFile(filepath.Join(dir, file), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(picture)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		return file, err
	}
}
