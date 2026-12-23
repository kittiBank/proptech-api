package devapi

import (
	"bytes"
	"context"
	"html/template"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"github.com/kittiBank/proptech-api/internal/integrations"
	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
)

// OAuthMock is what the consent page needs from a mock sign-in provider.
type OAuthMock interface {
	Accounts() []oauth.Profile
	IssueCode(ctx context.Context, userID string) (string, error)
}

// consentPage lists the test users. With a redirect each is a link back to the site, like the real
// provider; without one the codes are shown for Bruno and Swagger.
var consentPage = template.Must(template.New("consent").Parse(`<!DOCTYPE html>
<html lang="th">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Name}} (mock)</title>
<style>
body{font-family:system-ui,sans-serif;max-width:420px;margin:48px auto;padding:0 16px;color:#1f2933}
.tag{background:#fde68a;border-radius:4px;padding:2px 8px;font-size:13px}
.user{display:block;border:1px solid #cbd2d9;border-radius:8px;padding:12px 16px;margin:12px 0;color:inherit;text-decoration:none}
a.user:hover{border-color:#1f2933}
small{color:#616e7c}code{word-break:break-all}
</style>
</head>
<body>
<p><span class="tag">MOCK</span></p>
<h1>เข้าสู่ระบบด้วย {{.Name}}</h1>
<p>เลือกผู้ใช้ทดสอบ (หน้านี้มีเฉพาะ local และ staging)</p>
{{range .Users}}{{if .Link}}<a class="user" href="{{.Link}}">{{.Label}}<br><small>{{.Email}}</small></a>
{{else}}<div class="user">{{.Label}}<br><small>{{.Email}}</small><br>code: <code>{{.Code}}</code></div>
{{end}}{{end}}{{if .Cancel}}<p><a href="{{.Cancel}}">ยกเลิก</a></p>{{end}}
</body>
</html>
`))

type consentUser struct{ Label, Email, Code, Link string }

// oauthConsent handles GET /v1/dev/oauth/:provider: pick a test user, go back to redirect_uri with a
// one-time code and the caller's state. redirect_uri must be on one of the site's own origins.
func oauthConsent(mocks map[oauth.Provider]OAuthMock, origins []string) http.HandlerFunc {
	names := map[oauth.Provider]string{oauth.Google: "Google", oauth.LINE: "LINE"}
	return func(w http.ResponseWriter, r *http.Request) {
		integrations.MarkMock(r.Context())
		p := oauth.Provider(chi.URLParam(r, "provider"))
		m, ok := mocks[p]
		if !ok {
			httpx.NotFound(w, r)
			return
		}
		back, ok := redirectURL(r.URL.Query().Get("redirect_uri"), origins)
		if !ok {
			httpx.Error(w, r, apperr.BadRequest("redirect_uri ไม่ได้รับอนุญาต"))
			return
		}
		state := r.URL.Query().Get("state")
		page := struct {
			Name, Cancel string
			Users        []consentUser
		}{Name: names[p]}
		if back != nil {
			page.Cancel = withParams(back, "error", "access_denied", state)
		}
		for _, a := range m.Accounts() {
			code, err := m.IssueCode(r.Context(), a.UserID)
			if err != nil {
				httpx.Error(w, r, err)
				return
			}
			u := consentUser{Label: a.FirstName + " " + a.LastName, Email: a.Email, Code: code}
			switch {
			case a.Email == "":
				u.Email = "ไม่แชร์อีเมล"
			case !a.EmailVerified:
				u.Email += " (ยังไม่ยืนยัน)"
			}
			if back != nil {
				u.Link = withParams(back, "code", code, state)
			}
			page.Users = append(page.Users, u)
		}
		var buf bytes.Buffer
		if err := consentPage.Execute(&buf, page); err != nil {
			httpx.Error(w, r, err)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Mock", "true")
		_, _ = w.Write(buf.Bytes())
	}
}

// redirectURL parses raw and checks its origin. An empty raw is fine and gives nil.
func redirectURL(raw string, origins []string) (*url.URL, bool) {
	if raw == "" {
		return nil, true
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" {
		return nil, false
	}
	for _, o := range origins {
		if u.Scheme+"://"+u.Host == o {
			return u, true
		}
	}
	return nil, false
}

// withParams adds key=value and the state to a copy of u.
func withParams(u *url.URL, key, value, state string) string {
	cp := *u
	q := cp.Query()
	q.Set(key, value)
	if state != "" {
		q.Set("state", state)
	}
	cp.RawQuery = q.Encode()
	return cp.String()
}
