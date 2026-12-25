//go:build integration

package identity_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	macChrome    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	iphoneSafari = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1"
)

type obj = map[string]any

// signedUp returns a browser signed in to a new account.
func (e *env) signedUp() *browser {
	e.t.Helper()
	b := e.browser()
	b.ua = macChrome
	r := b.do(http.MethodPost, "/v1/auth/register", newUser)
	require.Equal(e.t, http.StatusCreated, r.Status, string(r.raw))
	return b
}

func (e *env) login(password string) (*browser, resp) {
	b := e.browser()
	b.ua = iphoneSafari
	return b, b.do(http.MethodPost, "/v1/auth/login", obj{"email": "somchai@example.com", "password": password, "remember": true})
}

func fetch(t *testing.T, link string) (int, []byte) {
	t.Helper()
	res, err := http.Get(link)
	require.NoError(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return res.StatusCode, body
}

func TestAccount_profile(t *testing.T) {
	e := setup(t)
	b := e.signedUp()

	p := b.do(http.MethodGet, "/v1/me/profile", nil)
	require.Equal(t, http.StatusOK, p.Status, string(p.raw))
	assert.Equal(t, "somchai@example.com", p.data()["email"])
	assert.NotContains(t, p.data(), "phone")
	assert.Equal(t, obj{"email": true, "line": false, "web": true}, p.data()["notifications"].(obj)["message"])
	assert.Equal(t, "Mac, Chrome", p.data()["devices"].([]any)[0].(obj)["name"])

	p = b.do(http.MethodPatch, "/v1/me/profile", obj{
		"firstName": "นก", "phone": "081-234-5678", "lineId": "nok.th", "language": "en", "marketingOptIn": true,
		"notifications": obj{"message": obj{"email": false, "line": true, "web": true}},
	})
	require.Equal(t, http.StatusOK, p.Status, string(p.raw))
	for k, want := range (obj{"firstName": "นก", "lastName": "ใจดี", "phone": "0812345678", "lineId": "nok.th", "language": "en", "marketingOptIn": true}) {
		assert.Equal(t, want, p.data()[k], k)
	}
	again := b.do(http.MethodPatch, "/v1/me/profile", obj{"notifications": obj{"message": obj{"email": false, "line": false, "web": true}}})
	require.Equal(t, http.StatusOK, again.Status, string(again.raw))
	n := b.do(http.MethodGet, "/v1/me/profile", nil).data()["notifications"].(obj)
	assert.Equal(t, obj{"email": false, "line": false, "web": true}, n["message"])
	assert.Equal(t, obj{"email": true, "line": true, "web": true}, n["price_drop"])
	var rows, consents int64
	require.NoError(t, e.g.Table("notification_preferences").Count(&rows).Error)
	require.NoError(t, e.g.Table("user_consents").Where("kind = 'marketing' AND granted").Count(&consents).Error)
	assert.Equal(t, []int64{1, 1}, []int64{rows, consents}, "one switch differs from the defaults")

	for name, body := range map[string]obj{
		"phone": {"phone": "123"}, "language": {"language": "fr"}, "lastName": {"lastName": " "},
		"notifications.spam":           {"notifications": obj{"spam": obj{"email": true, "line": true, "web": true}}},
		"notifications[message].email": {"notifications": obj{"message": obj{"line": true, "web": true}}},
	} {
		r := b.do(http.MethodPatch, "/v1/me/profile", body)
		assert.Equal(t, http.StatusUnprocessableEntity, r.Status, name)
		assert.Contains(t, r.Body["error"].(obj)["fields"], name)
	}
	assert.Equal(t, http.StatusUnauthorized, e.browser().do(http.MethodGet, "/v1/me/profile", nil).Status)
	assert.Equal(t, http.StatusForbidden, b.send(http.MethodPatch, "/v1/me/profile", obj{}, webOrigin, false).Status, "CSRF")
}

func TestAccount_avatar(t *testing.T) {
	e := setup(t)
	b := e.signedUp()
	var img bytes.Buffer
	require.NoError(t, png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	photo := "data:image/png;base64," + base64.StdEncoding.EncodeToString(img.Bytes())

	p := b.do(http.MethodPatch, "/v1/me/profile", obj{"avatarUrl": photo})
	require.Equal(t, http.StatusOK, p.Status, string(p.raw))
	link, _ := p.data()["avatarUrl"].(string)
	status, body := fetch(t, link)
	assert.Equal(t, http.StatusOK, status, "public: no signature needed")
	assert.Equal(t, img.Bytes(), body)

	p = b.do(http.MethodPatch, "/v1/me/profile", obj{"firstName": "นก"})
	assert.Equal(t, link, p.data()["avatarUrl"], "left alone when not sent")
	p = b.do(http.MethodPatch, "/v1/me/profile", obj{"avatarUrl": nil})
	require.Equal(t, http.StatusOK, p.Status, string(p.raw))
	assert.NotContains(t, p.data(), "avatarUrl")
	status, _ = fetch(t, link)
	assert.Equal(t, http.StatusNotFound, status, "file deleted")
	assert.Equal(t, http.StatusUnprocessableEntity, b.do(http.MethodPatch, "/v1/me/profile", obj{"avatarUrl": link}).Status)
}

func TestAccount_onboarding(t *testing.T) {
	e := setup(t)
	b := e.signedUp()
	prefs := obj{"intent": "buy", "types": []string{"condo"}, "lines": []string{"mrt-blue"}, "budget": "3-5m", "alerts": obj{"email": true, "line": false}}
	r := b.do(http.MethodPatch, "/v1/me/onboarding", obj{"role": "agent", "preferences": prefs})
	require.Equal(t, http.StatusOK, r.Status, string(r.raw))
	assert.Equal(t, []any{true, "agent"}, []any{r.data()["onboarded"], r.data()["role"]})
	assert.Equal(t, "3-5m", r.data()["preferences"].(obj)["budget"])
	assert.Equal(t, http.StatusOK, b.do(http.MethodGet, "/v1/test/seller", nil).Status, "the role works at once")
	assert.Equal(t, http.StatusOK, b.do(http.MethodPatch, "/v1/me/onboarding", obj{}).Status)
	for _, bad := range []obj{{"role": "admin"}, {"role": "developer"}, {"preferences": obj{"intent": "buy"}}} {
		assert.Equal(t, http.StatusUnprocessableEntity, b.do(http.MethodPatch, "/v1/me/onboarding", bad).Status, "%v", bad)
	}
}

func TestAccount_phoneOTP(t *testing.T) {
	e := setup(t)
	b := e.signedUp()
	assert.Equal(t, http.StatusBadRequest, b.do(http.MethodPost, "/v1/me/phone/otp", nil).Status, "no phone")
	require.Equal(t, http.StatusOK, b.do(http.MethodPatch, "/v1/me/profile", obj{"phone": "0812345678"}).Status)
	assert.Equal(t, http.StatusBadRequest, b.do(http.MethodPost, "/v1/me/phone/verify", obj{"code": "000000"}).Status, "nothing requested yet")

	r := b.do(http.MethodPost, "/v1/me/phone/otp", nil)
	require.Equal(t, http.StatusAccepted, r.Status, string(r.raw))
	assert.Equal(t, true, r.Body["meta"].(obj)["mock"])
	sent, err := e.outbox.List(t.Context())
	require.NoError(t, err)
	require.Len(t, sent, 1)
	assert.Equal(t, "0812345678", sent[0].To)
	v := b.do(http.MethodPost, "/v1/me/phone/verify", obj{"code": regexp.MustCompile(`\d{6}`).FindString(sent[0].Body)})
	require.Equal(t, http.StatusOK, v.Status, string(v.raw))
	assert.Equal(t, true, v.data()["phoneVerified"])

	changed := b.do(http.MethodPatch, "/v1/me/profile", obj{"phone": "0899999999"})
	assert.Equal(t, false, changed.data()["phoneVerified"])
	require.Equal(t, http.StatusAccepted, b.do(http.MethodPost, "/v1/me/phone/otp", nil).Status)
	assert.Equal(t, http.StatusOK, b.do(http.MethodPost, "/v1/me/phone/verify", obj{"code": "000000"}).Status, "mock test code")
	require.Equal(t, http.StatusAccepted, b.do(http.MethodPost, "/v1/me/phone/otp", nil).Status)
	assert.Equal(t, http.StatusTooManyRequests, b.do(http.MethodPost, "/v1/me/phone/otp", nil).Status)
}

func TestAccount_passwordAndDevices(t *testing.T) {
	e := setup(t)
	mac := e.signedUp()
	phone, in := e.login("Password1")
	require.Equal(t, http.StatusOK, in.Status)
	assert.Len(t, mac.do(http.MethodGet, "/v1/me/profile", nil).data()["devices"], 2)

	require.Equal(t, http.StatusOK, mac.do(http.MethodPost, "/v1/me/sessions/revoke-others", nil).Status)
	assert.Nil(t, phone.do(http.MethodGet, "/v1/auth/me", nil).Body["data"])
	assert.Len(t, mac.do(http.MethodGet, "/v1/me/profile", nil).data()["devices"], 1)

	phone, in = e.login("Password1")
	require.Equal(t, http.StatusOK, in.Status)
	assert.Equal(t, http.StatusUnprocessableEntity, mac.do(http.MethodPost, "/v1/me/password", obj{"currentPassword": "Password1", "newPassword": "short"}).Status)
	ok := mac.do(http.MethodPost, "/v1/me/password", obj{"currentPassword": "Password1", "newPassword": "NewPass99"})
	require.Equal(t, http.StatusOK, ok.Status, string(ok.raw))
	assert.NotNil(t, mac.do(http.MethodGet, "/v1/auth/me", nil).Body["data"], "this device stays")
	assert.Nil(t, phone.do(http.MethodGet, "/v1/auth/me", nil).Body["data"], "the other is signed out")
	_, in = e.login("NewPass99")
	assert.Equal(t, http.StatusOK, in.Status)

	for range 3 {
		assert.Equal(t, http.StatusBadRequest, mac.do(http.MethodPost, "/v1/me/password", obj{"currentPassword": "guess1234", "newPassword": "NewPass11"}).Status)
	}
	assert.Equal(t, http.StatusTooManyRequests, mac.do(http.MethodPost, "/v1/me/password", obj{"currentPassword": "NewPass99", "newPassword": "NewPass11"}).Status)

	sso := e.browser()
	require.Equal(t, http.StatusOK, sso.do(http.MethodPost, "/v1/auth/oauth/google", nil).Status)
	r := sso.do(http.MethodPost, "/v1/me/password", obj{"currentPassword": "x", "newPassword": "NewPass11"})
	assert.Equal(t, "password_not_set", r.code())
}

func TestAccount_dataExport(t *testing.T) {
	e := setup(t)
	b := e.signedUp()
	r := b.do(http.MethodPost, "/v1/me/data-export", nil)
	require.Equal(t, http.StatusAccepted, r.Status, string(r.raw))
	id := r.data()["jobId"]
	assert.NotEmpty(t, id)
	assert.Equal(t, id, b.do(http.MethodPost, "/v1/me/data-export", nil).data()["jobId"], "still on its way")

	e.runJobs("user.data_export")
	link := regexp.MustCompile(`http\S+\.zip\?\S+`).FindString(e.sender.last().Text)
	status, body := fetch(t, link)
	require.Equal(t, http.StatusOK, status, string(body))
	z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	require.NoError(t, err)
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	assert.Equal(t, []string{"account.json", "notification_preferences.json"}, names)
	unsigned, _, _ := strings.Cut(link, "?")
	status, _ = fetch(t, unsigned)
	assert.Equal(t, http.StatusForbidden, status, "private without the signature")
	assert.Equal(t, http.StatusTooManyRequests, b.do(http.MethodPost, "/v1/me/data-export", nil).Status)

	e.runJobs("user.data_export_expire")
	status, _ = fetch(t, link)
	assert.Equal(t, http.StatusNotFound, status, "file deleted")
	var state string
	require.NoError(t, e.g.Raw(`SELECT status FROM data_exports`).Scan(&state).Error)
	assert.Equal(t, "expired", state)
}

func TestAccount_deleteThenAnonymise(t *testing.T) {
	e := setup(t)
	b := e.signedUp()
	require.Equal(t, http.StatusOK, b.do(http.MethodPost, "/v1/me/linked/google", nil).Status)
	require.Equal(t, http.StatusOK, b.do(http.MethodPatch, "/v1/me/profile", obj{
		"phone": "0812345678", "lineId": "nok", "notifications": obj{"message": obj{"email": false, "line": true, "web": true}},
	}).Status)
	id := b.do(http.MethodGet, "/v1/auth/me", nil).data()["id"]
	other, in := e.login("Password1")
	require.Equal(t, http.StatusOK, in.Status)

	del := b.do(http.MethodDelete, "/v1/me", nil)
	require.Equal(t, http.StatusOK, del.Status, string(del.raw))
	assert.Nil(t, other.do(http.MethodGet, "/v1/auth/me", nil).Body["data"], "signed out everywhere")
	assert.Equal(t, http.StatusUnauthorized, b.do(http.MethodGet, "/v1/me/profile", nil).Status)
	_, in = e.login("Password1")
	assert.Equal(t, http.StatusUnauthorized, in.Status, "signing in doesn't bring it back")
	var events int64
	require.NoError(t, e.g.Raw(`SELECT count(*) FROM outbox WHERE exchange = 'proptech.events' AND routing_key = 'user.deleted'`).Scan(&events).Error)
	assert.Equal(t, int64(1), events)

	// The email and the Google account are free again.
	fresh := e.signedUp()
	link := fresh.do(http.MethodPost, "/v1/me/linked/google", nil)
	require.Equal(t, http.StatusOK, link.Status, string(link.raw))

	sweep := func() {
		require.NoError(t, e.g.Exec(`INSERT INTO outbox (id, exchange, routing_key, payload, headers, created_at)
			SELECT x, 'proptech.jobs', 'user.closed_sweep',
			  jsonb_build_object('id', x, 'type', 'user.closed_sweep', 'occurredAt', '2026-12-25T00:00:00Z', 'data', '{}'::jsonb), '{}', now()
			FROM gen_random_uuid() x`).Error)
		e.runJobs("user.closed_sweep")
	}
	queued := func() (n int64) {
		require.NoError(t, e.g.Raw(`SELECT count(*) FROM outbox WHERE routing_key = 'user.anonymise'`).Scan(&n).Error)
		return n
	}
	sweep()
	assert.Zero(t, queued(), "still in the grace period")
	require.NoError(t, e.g.Exec(`UPDATE users SET deleted_at = now() - interval '31 days' WHERE id = ?`, id).Error)
	sweep()
	require.Equal(t, int64(1), queued())
	e.runJobs("user.anonymise")
	sweep()
	assert.Equal(t, int64(1), queued(), "done once")

	var row struct {
		Email, FirstName                       string
		Phone, LineID, PasswordHash, AvatarKey *string
		Anonymised                             bool
	}
	require.NoError(t, e.g.Raw(`SELECT email, first_name, phone, line_id, password_hash, avatar_key, anonymised_at IS NOT NULL AS anonymised
		FROM users WHERE id = ?`, id).Scan(&row).Error)
	assert.Contains(t, row.Email, "@deleted.invalid")
	assert.NotEqual(t, "สมชาย", row.FirstName)
	assert.True(t, row.Anonymised)
	assert.Equal(t, []*string{nil, nil, nil, nil}, []*string{row.Phone, row.LineID, row.PasswordHash, row.AvatarKey})
	var prefs int64
	require.NoError(t, e.g.Table("notification_preferences").Where("user_id = ?", id).Count(&prefs).Error)
	assert.Zero(t, prefs)
	assert.Equal(t, "somchai@example.com", fresh.do(http.MethodGet, "/v1/me/profile", nil).data()["email"], "the new account is untouched")
}
