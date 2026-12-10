package admin

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/ratelimit"
)

// accountLogin signs in with a SATMAKON account.
func (e *env) accountLogin(username, password string) (int, map[string]any, string) {
	e.t.Helper()
	status, body, cookies := e.do("POST", "/v1/admin/login", "", map[string]string{"kind": "satmakon", "login": username, "password": password}, true)
	for _, c := range cookies {
		if c.Name == CookieName {
			return status, body, c.Value
		}
	}
	return status, body, ""
}

func TestAccounts(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	_, _, it := e.login("boss", "pw-boss")
	_, _, branch := e.login("novza", "pw-novza")

	// Only the access right makes accounts, and only roles it may give.
	if status, body, _ := e.do("POST", "/v1/admin/accounts", branch, map[string]any{"username": "madina.k", "name": "Madina K", "role": "examiner"}, true); status != http.StatusForbidden {
		t.Errorf("an admin makes an account: %d %v", status, body)
	}
	if status, body, _ := e.do("POST", "/v1/admin/accounts", it, map[string]any{"username": "boss2", "name": "Boss Two", "role": "ceo"}, true); status != http.StatusForbidden || code(body) != CodeRoleProtected {
		t.Errorf("a CEO account from the panel: %d %v", status, body)
	}
	for _, c := range []struct {
		req  map[string]any
		want int
		code string
	}{
		{map[string]any{"username": "1madina", "name": "Madina K", "role": "examiner"}, http.StatusUnprocessableEntity, CodeInvalidUsername},
		{map[string]any{"username": "madina k", "name": "Madina K", "role": "examiner"}, http.StatusUnprocessableEntity, CodeInvalidUsername},
		{map[string]any{"username": "madina.k", "name": "   ", "role": "examiner"}, http.StatusBadRequest, "bad_request"},
		{map[string]any{"username": "madina.k", "name": "Madina K", "role": "admin"}, http.StatusBadRequest, "bad_request"},
		{map[string]any{"username": "madina.k", "name": "Madina K", "role": "owner"}, http.StatusBadRequest, "bad_request"},
	} {
		if status, body, _ := e.do("POST", "/v1/admin/accounts", it, c.req, true); status != c.want || code(body) != c.code {
			t.Errorf("%v: %d %v, want %d %s", c.req, status, body, c.want, c.code)
		}
	}

	status, made, _ := e.do("POST", "/v1/admin/accounts", it, map[string]any{"username": " Madina.K ", "name": " Madina   Karimova ", "role": "examiner"}, true)
	if status != http.StatusCreated || made["username"] != "madina.k" || made["name"] != "Madina Karimova" || made["token"] == "" {
		t.Fatalf("make an account: %d %v", status, made)
	}
	id := int32(made["member_id"].(float64))
	token := made["token"].(string)
	if status, body, _ := e.do("POST", "/v1/admin/accounts", it, map[string]any{"username": "madina.k", "name": "Another", "role": "examiner"}, true); status != http.StatusConflict || code(body) != CodeUsernameTaken {
		t.Errorf("the same username again: %d %v", status, body)
	}

	// No password yet: nothing signs in.
	if status, body, _ := e.accountLogin("madina.k", ""); status != http.StatusBadRequest {
		t.Errorf("an empty password: %d %v", status, body)
	}
	if status, body, _ := e.accountLogin("madina.k", "anything at all"); status != http.StatusUnauthorized || code(body) != CodeInvalidCredentials {
		t.Errorf("before the setup: %d %v", status, body)
	}

	// The setup link: whom it is for, then the password, once.
	if status, _, _ := e.do("POST", "/v1/admin/setup/check", "", map[string]string{"token": token}, false); status != http.StatusForbidden {
		t.Errorf("setup without the header: %d", status)
	}
	if status, body, _ := e.do("POST", "/v1/admin/setup/check", "", map[string]string{"token": "made-up"}, true); status != http.StatusGone || code(body) != CodeSetupInvalid {
		t.Errorf("a made-up link: %d %v", status, body)
	}
	if status, body, _ := e.do("POST", "/v1/admin/setup/check", "", map[string]string{"token": token}, true); status != http.StatusOK || body["username"] != "madina.k" || body["name"] != "Madina Karimova" {
		t.Errorf("check the link: %d %v", status, body)
	}
	for _, weak := range []string{"short", "my madina.k password", "MADINA.Kpassword1"} {
		if status, body, _ := e.do("POST", "/v1/admin/setup", "", map[string]string{"token": token, "password": weak}, true); status != http.StatusUnprocessableEntity || code(body) != CodeWeakPassword {
			t.Errorf("password %q: %d %v", weak, status, body)
		}
	}
	const first = "correct horse battery"
	if status, body, _ := e.do("POST", "/v1/admin/setup", "", map[string]string{"token": token, "password": first}, true); status != http.StatusOK || body["username"] != "madina.k" {
		t.Fatalf("set the password: %d %v", status, body)
	}
	if status, body, _ := e.do("POST", "/v1/admin/setup", "", map[string]string{"token": token, "password": "another good one"}, true); status != http.StatusGone || code(body) != CodeSetupInvalid {
		t.Errorf("the link a second time: %d %v", status, body)
	}

	// Signing in: the username in any case, only as a SATMAKON account.
	if status, body, _ := e.login("madina.k", first); status != http.StatusUnauthorized {
		t.Errorf("a SATMAKON account through HolliHop: %d %v", status, body)
	}
	if status, body, _ := e.accountLogin("madina.k", "wrong password"); status != http.StatusUnauthorized || code(body) != CodeInvalidCredentials {
		t.Errorf("a wrong password: %d %v", status, body)
	}
	status, me, cookie := e.accountLogin("MADINA.K", first)
	if status != http.StatusOK || me["member_type"] != TypeAccount || me["role"] != "examiner" || me["name"] != "Madina Karimova" || cookie == "" {
		t.Fatalf("sign in: %d %v", status, me)
	}
	if status, body, _ := e.do("POST", "/v1/admin/login", "", map[string]string{"kind": "telegram", "login": "madina.k", "password": first}, true); status != http.StatusBadRequest {
		t.Errorf("an unknown kind: %d %v", status, body)
	}

	// The list shows the account, its username and that it is set up.
	_, list, _ := e.do("GET", "/v1/admin/access", it, nil, false)
	var entry map[string]any
	for _, a := range list["access"].([]any) {
		if m := a.(map[string]any); m["member_type"] == TypeAccount {
			entry = m
		}
	}
	if entry == nil || entry["username"] != "madina.k" || entry["password_set"] != true || entry["setup_expires_at"] != nil || entry["last_login_at"] == nil {
		t.Errorf("the account in the list: %v", entry)
	}

	// A new link: the old password works until it is used, then every
	// session of the account ends. (A fresh sign-in limit: the five tries a
	// name has are spent.)
	e.h.byLogin = ratelimit.New(loginLimit, window)
	if _, err := e.svc.NewSetupLink(ctx, &Principal{MemberType: TypeAccount, MemberID: id, Role: RoleIT}, id); !errors.Is(err, ErrSelf) {
		t.Errorf("one's own link: %v", err)
	}
	status, again, _ := e.do("POST", fmt.Sprintf("/v1/admin/accounts/%d/setup", id), it, nil, true)
	if status != http.StatusOK || again["token"] == "" || again["token"] == token {
		t.Fatalf("a new link: %d %v", status, again)
	}
	if status, _, _ := e.accountLogin("madina.k", first); status != http.StatusOK {
		t.Errorf("the old password before the new link is used: %d", status)
	}
	const second = "a new long passphrase"
	if status, body, _ := e.do("POST", "/v1/admin/setup", "", map[string]string{"token": again["token"].(string), "password": second}, true); status != http.StatusOK {
		t.Fatalf("use the new link: %d %v", status, body)
	}
	if status, _, _ := e.do("GET", "/v1/admin/me", cookie, nil, false); status != http.StatusUnauthorized {
		t.Errorf("a session from before the new password: %d", status)
	}
	if status, _, _ := e.accountLogin("madina.k", first); status != http.StatusUnauthorized {
		t.Errorf("the old password: %d", status)
	}
	if status, _, _ := e.accountLogin("madina.k", second); status != http.StatusOK {
		t.Errorf("the new password: %d", status)
	}

	// An expired link.
	status, late, _ := e.do("POST", fmt.Sprintf("/v1/admin/accounts/%d/setup", id), it, nil, true)
	if status != http.StatusOK {
		t.Fatal(status)
	}
	e.svc.now = func() time.Time { return time.Now().Add(SetupTTL + time.Minute) }
	if status, body, _ := e.do("POST", "/v1/admin/setup", "", map[string]string{"token": late["token"].(string), "password": "yet another passphrase"}, true); status != http.StatusGone || code(body) != CodeSetupInvalid {
		t.Errorf("an expired link: %d %v", status, body)
	}
	e.svc.now = time.Now

	// Its role changes like anyone's; taking its access away deletes it.
	e.h.byLogin = ratelimit.New(loginLimit, window)
	if status, body, _ := e.do("PUT", fmt.Sprintf("/v1/admin/access/account/%d", id), it, map[string]any{"role": "methodist"}, true); status != http.StatusOK {
		t.Errorf("change the account's role: %d %v", status, body)
	}
	_, me, _ = e.accountLogin("madina.k", second)
	if me["role"] != "methodist" {
		t.Errorf("role after the change: %v", me["role"])
	}
	if status, body, _ := e.do("DELETE", fmt.Sprintf("/v1/admin/access/account/%d", id), it, nil, true); status != http.StatusOK {
		t.Errorf("remove the account: %d %v", status, body)
	}
	if status, _, _ := e.accountLogin("madina.k", second); status != http.StatusUnauthorized {
		t.Errorf("a removed account signs in: %d", status)
	}
	if _, err := e.svc.AccountByUsername(ctx, "madina.k"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the removed account is still there: %v", err)
	}
	if status, _, _ := e.do("POST", fmt.Sprintf("/v1/admin/accounts/%d/setup", id), it, nil, true); status != http.StatusNotFound {
		t.Errorf("a link for a removed account: %d", status)
	}
	_, hist, _ := e.do("GET", "/v1/admin/access/history", it, nil, false)
	kinds := 0
	for _, c := range hist["changes"].([]any) {
		if c.(map[string]any)["member_type"] == TypeAccount {
			kinds++
		}
	}
	if kinds != 3 { // given, changed, removed
		t.Errorf("the account's history: %d changes", kinds)
	}

	// The server command makes a CEO account; the username is free again.
	link, err := e.svc.CreateAccount(ctx, nil, "madina.k", "Madina Karimova", RoleCEO, nil)
	if err != nil || link.Account.Username != "madina.k" {
		t.Fatalf("a CEO account from the server: %v %+v", err, link)
	}
	if status, body, _ := e.do("POST", fmt.Sprintf("/v1/admin/accounts/%d/setup", link.Account.ID), it, nil, true); status != http.StatusForbidden || code(body) != CodeRoleProtected {
		t.Errorf("the IT moderator's link for the CEO: %d %v", status, body)
	}
	if _, err := e.svc.NewSetupLink(ctx, nil, link.Account.ID); err != nil {
		t.Errorf("the server's link for the CEO: %v", err)
	}
	if _, err := e.svc.CreateAccount(ctx, nil, "nodira.n", "Nodira", RoleAdmin, []int32{3, 99}); !errors.Is(err, ErrUnknownOffice) {
		t.Errorf("an unknown branch: %v", err)
	}
}

func TestNormalizeUsername(t *testing.T) {
	for in, want := range map[string]string{"Madina.K": "madina.k", " ali_99 ": "ali_99", "abc": "abc"} {
		if got, err := NormalizeUsername(in); err != nil || got != want {
			t.Errorf("NormalizeUsername(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"ab", "9abc", "abc.", "ab c", "abç", "a-b-c", "_abc", "abcdefghijklmnopqrstuvwxyz12345"} {
		if _, err := NormalizeUsername(bad); err == nil {
			t.Errorf("NormalizeUsername(%q) took it", bad)
		}
	}
}
