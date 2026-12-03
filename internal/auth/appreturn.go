package auth

import (
	"html"
	"net/http"
	"net/url"
	"strings"
)

// The phone app (makonbook-mobile) starts Google's and Telegram's sign-in in
// the phone's browser and has to get back out of it. It asks for that with
// the return value ReturnApp; the callback then answers a link in the app's
// own scheme instead of a page of the web app:
//
//	makonbookmobile://auth/google?ticket=…    (or ?error=…)
//	makonbookmobile://auth/telegram?ticket=…  signing in (or ?error=…)
//	makonbookmobile://phone?ticket=…          proving the signed-in person's number (or ?error=…)
//
// The app trades the ticket exactly as the web does (POST …/ticket, or
// POST /v1/me/phone/telegram). Google's start sets a cookie the callback
// reads, so the app opens the start on WEB_ORIGIN, where the callback is; it
// learns that address from GET /v1/app/config (web_origin).

const (
	// ReturnApp as the `return` of a sign-in start means: come back into the
	// phone app. It is not a path, so it can never be one of the web's.
	ReturnApp = "app"
	// AppScheme is the phone app's link scheme (`scheme` in its app.json).
	AppScheme = "makonbookmobile"

	appGoogleScreen   = "auth/google"
	appTelegramScreen = "auth/telegram"
	appPhoneScreen    = "phone"
)

// returnTarget keeps what a sign-in start may come back to: the phone app,
// or a path on the web's own origin ("/" for anything else).
func returnTarget(p string) string {
	if p == ReturnApp {
		return ReturnApp
	}
	return safeReturn(p)
}

// appLink is a link into the phone app: a screen, and one value for it.
func appLink(screen, key, value string) string {
	return AppScheme + "://" + screen + "?" + url.Values{key: {value}}.Encode()
}

func isAppLink(location string) bool { return strings.HasPrefix(location, AppScheme+"://") }

// sendBack ends a sign-in's round trip in the browser. For the web it is a
// redirect to the web's page. For the phone app it is a small page that
// opens the app: a browser doesn't always follow a redirect into another app
// by itself (some want a tap), so the page tries on its own and also offers
// the link as a button. Nothing is kept or passed on: no cache, no referrer.
func sendBack(w http.ResponseWriter, r *http.Request, location string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if !isAppLink(location) {
		http.Redirect(w, r, location, http.StatusFound) //nolint:gosec // G710: always WEB_ORIGIN's page; what the request adds is checked by safeReturn
		return
	}
	link := html.EscapeString(location)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="0;url=` + link + `">
<title>SATMAKON</title>
<style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#fbfbfb;color:#10131a;font:500 16px/1.5 system-ui,sans-serif}
main{max-width:320px;padding:24px;text-align:center}
h1{margin:0 0 8px;font-size:22px;color:#1a0b3d}
p{margin:0 0 20px;color:#5b6472}
a{display:block;padding:14px 20px;border-radius:14px;background:#3e008e;color:#fff;font-weight:700;text-decoration:none}
@media (prefers-color-scheme:dark){body{background:#161618;color:#eceef2}h1{color:#eceef2}p{color:#a3abb8}a{background:#7c3aed}}
</style>
</head>
<body>
<main>
<h1>Back to SATMAKON</h1>
<p>If the app doesn’t open by itself, tap the button.</p>
<a href="` + link + `">Open the app</a>
</main>
</body>
</html>
`))
}
