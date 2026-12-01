package server

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SkillfulHacking/rankfile/relay/internal/store"
	"github.com/SkillfulHacking/rankfile/relay/internal/webauthn"
)

const magicTTL = 15 * time.Minute

type meResponse struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Email    string `json:"email,omitempty"`
	Passkeys int    `json:"passkeys"`
}

func me(u *store.User) meResponse {
	return meResponse{ID: u.ID, Name: u.Name, Email: u.Email, Passkeys: len(u.Credentials)}
}

func normalizeEmail(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) > 254 || strings.ContainsAny(s, "\r\n<>\" ") {
		return "", false
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || !strings.Contains(s, "@") {
		return "", false
	}
	return strings.ToLower(s), true
}

func cleanName(s string) (string, bool) {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '​' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	s = strings.Join(strings.Fields(s), " ")
	n := utf8.RuneCountInString(s)
	return s, n >= 1 && n <= 24
}

// publicURL is how browsers reach this relay (used in links).
func (s *Server) publicURL(r *http.Request) string {
	if s.cfg.PublicURL != "" {
		return strings.TrimRight(s.cfg.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil || (s.cfg.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) appLink(r *http.Request, returnTo, fragment string, extra url.Values) string {
	q := url.Values{"relay": {s.publicURL(r)}}
	for k, v := range extra {
		q[k] = v
	}
	base, _, _ := strings.Cut(returnTo, "#")
	return base + "#/" + fragment + "?" + q.Encode()
}

func (s *Server) magicStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		ReturnTo string `json:"returnTo"`
		Invite   string `json:"invite"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok {
		writeErr(w, http.StatusBadRequest, "enter a valid email address")
		return
	}
	if !s.returnToAllowed(r, req.ReturnTo) {
		writeErr(w, http.StatusBadRequest, "this app isn't allowed to use this relay (add it with -app-origin)")
		return
	}
	if !s.limits.allow("magic-ip:"+s.clientIP(r), 10, 20) || !s.limits.allow("magic-email:"+email, 3, 6) {
		writeErr(w, http.StatusTooManyRequests, "too many sign-in links requested — try again later")
		return
	}
	if len(req.Invite) > 64 {
		req.Invite = ""
	}
	tok := randToken(32)
	s.db.Tx(func(d *store.Data) {
		d.Magic[hashToken(tok)] = &store.MagicToken{Email: email, Invite: req.Invite, ExpiresAt: time.Now().Add(magicTTL).UnixMilli()}
	})
	extra := url.Values{}
	if req.Invite != "" {
		extra.Set("invite", req.Invite)
	}
	link := s.appLink(r, req.ReturnTo, "auth/magic/"+tok, extra)
	delivery := s.deliverLink(email, "Your Rankfile sign-in link", "Tap to sign in to Rankfile:", link)
	// Same answer whether or not the address has an account (no account enumeration).
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "delivery": delivery})
}

func (s *Server) magicVerify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := readJSON(r, &req); err != nil || req.Token == "" {
		writeErr(w, http.StatusBadRequest, "missing token")
		return
	}
	if !s.limits.allow("verify-ip:"+s.clientIP(r), 30, 60) {
		writeErr(w, http.StatusTooManyRequests, "slow down")
		return
	}
	var user *store.User
	now := time.Now()
	s.db.Tx(func(d *store.Data) {
		h := hashToken(req.Token)
		mt := d.Magic[h]
		if mt == nil || mt.ExpiresAt < now.UnixMilli() {
			return
		}
		delete(d.Magic, h) // single use
		for _, u := range d.Users {
			if u.Email == mt.Email {
				user = u
				break
			}
		}
		if user == nil {
			name, _, _ := strings.Cut(mt.Email, "@")
			if n, ok := cleanName(name); ok {
				name = n
			} else {
				name = "Player"
			}
			user = &store.User{ID: newID(), Name: name, Email: mt.Email, CreatedAt: now.UnixMilli()}
			d.Users[user.ID] = user
		}
	})
	if user == nil {
		writeErr(w, http.StatusUnauthorized, "this sign-in link is used or expired")
		return
	}
	tok := s.newSession(user.ID)
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "me": me(user)})
}

func (s *Server) guest(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.OpenSignup {
		writeErr(w, http.StatusForbidden, "this relay requires email or passkey sign-in")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name, ok := cleanName(req.Name)
	if !ok {
		writeErr(w, http.StatusBadRequest, "pick a name of 1–24 characters")
		return
	}
	if !s.limits.allow("guest-ip:"+s.clientIP(r), 5, 10) {
		writeErr(w, http.StatusTooManyRequests, "too many new accounts from here — try later")
		return
	}
	u := &store.User{ID: newID(), Name: name, CreatedAt: time.Now().UnixMilli()}
	s.db.Tx(func(d *store.Data) { d.Users[u.ID] = u })
	writeJSON(w, http.StatusOK, map[string]any{"token": s.newSession(u.ID), "me": me(u)})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, cu ctxUser) {
	s.db.Tx(func(d *store.Data) { delete(d.Sessions, hashToken(cu.token)) })
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request, cu ctxUser) {
	writeJSON(w, http.StatusOK, me(cu.user))
}

func (s *Server) patchMe(w http.ResponseWriter, r *http.Request, cu ctxUser) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name, ok := cleanName(req.Name)
	if !ok {
		writeErr(w, http.StatusBadRequest, "pick a name of 1–24 characters")
		return
	}
	var out meResponse
	s.db.Tx(func(d *store.Data) {
		if u := d.Users[cu.user.ID]; u != nil {
			u.Name = name
			out = me(u)
		}
	})
	s.hub.userRenamed(cu.user.ID)
	writeJSON(w, http.StatusOK, out)
}

// ---- passkeys ----

func (s *Server) pkPut(id string, p pkSession) {
	s.pkMu.Lock()
	defer s.pkMu.Unlock()
	now := time.Now()
	for k, v := range s.pkSessions {
		if v.expires.Before(now) {
			delete(s.pkSessions, k)
		}
	}
	s.pkSessions[id] = p
}

func (s *Server) pkTake(id string) (pkSession, bool) {
	s.pkMu.Lock()
	defer s.pkMu.Unlock()
	p, ok := s.pkSessions[id]
	delete(s.pkSessions, id)
	return p, ok && p.expires.After(time.Now())
}

func randFill(b []byte) error {
	_, err := rand.Read(b)
	return err
}

func (s *Server) passkeyRegisterBegin(w http.ResponseWriter, r *http.Request, cu ctxUser) {
	pk := s.cfg.Passkeys
	if pk == nil {
		writeErr(w, http.StatusNotFound, "passkeys are not enabled on this relay")
		return
	}
	ch, _ := webauthn.NewChallenge(randFill)
	s.pkPut("reg:"+cu.user.ID, pkSession{challenge: ch, userID: cu.user.ID, expires: time.Now().Add(5 * time.Minute)})
	exclude := []map[string]any{}
	for _, c := range cu.user.Credentials {
		exclude = append(exclude, map[string]any{"type": "public-key", "id": webauthn.Encode(c.ID)})
	}
	label := cu.user.Email
	if label == "" {
		label = cu.user.Name
	}
	writeJSON(w, http.StatusOK, map[string]any{"publicKey": map[string]any{
		"challenge":          ch,
		"rp":                 map[string]any{"name": pk.RPName, "id": pk.RPID},
		"user":               map[string]any{"id": webauthn.Encode([]byte(cu.user.ID)), "name": label, "displayName": cu.user.Name},
		"pubKeyCredParams":   webauthn.PubKeyCredParams(),
		"timeout":            120000,
		"attestation":        "none",
		"excludeCredentials": exclude,
		"authenticatorSelection": map[string]any{
			"residentKey": "required", "requireResidentKey": true, "userVerification": "preferred",
		},
	}})
}

func (s *Server) passkeyRegisterFinish(w http.ResponseWriter, r *http.Request, cu ctxUser) {
	pk := s.cfg.Passkeys
	if pk == nil {
		writeErr(w, http.StatusNotFound, "passkeys are not enabled on this relay")
		return
	}
	var cred webauthn.CredentialJSON
	if err := decodeLoose(r, &cred); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sess, ok := s.pkTake("reg:" + cu.user.ID)
	if !ok {
		writeErr(w, http.StatusBadRequest, "passkey setup timed out — try again")
		return
	}
	reg, err := pk.FinishRegistration(cred, sess.challenge)
	if err != nil {
		s.log.Warn("passkey registration rejected", "user", cu.user.ID, "err", err)
		writeErr(w, http.StatusBadRequest, "passkey could not be verified")
		return
	}
	dup := false
	s.db.Tx(func(d *store.Data) {
		for _, u := range d.Users {
			for _, c := range u.Credentials {
				if bytes.Equal(c.ID, reg.ID) {
					dup = true
				}
			}
		}
		if u := d.Users[cu.user.ID]; u != nil && !dup && len(u.Credentials) < 10 {
			u.Credentials = append(u.Credentials, store.Credential{ID: reg.ID, PublicKey: reg.PublicKey, Alg: reg.Alg, SignCount: reg.SignCount, CreatedAt: time.Now().UnixMilli()})
		}
	})
	if dup {
		writeErr(w, http.StatusConflict, "that passkey is already registered")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) passkeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	pk := s.cfg.Passkeys
	if pk == nil {
		writeErr(w, http.StatusNotFound, "passkeys are not enabled on this relay")
		return
	}
	if !s.limits.allow("pk-ip:"+s.clientIP(r), 30, 120) {
		writeErr(w, http.StatusTooManyRequests, "slow down")
		return
	}
	ch, _ := webauthn.NewChallenge(randFill)
	id := randToken(16)
	s.pkPut("login:"+id, pkSession{challenge: ch, expires: time.Now().Add(5 * time.Minute)})
	writeJSON(w, http.StatusOK, map[string]any{
		"session":   id,
		"publicKey": map[string]any{"challenge": ch, "rpId": pk.RPID, "timeout": 120000, "userVerification": "preferred"},
	})
}

func (s *Server) passkeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	pk := s.cfg.Passkeys
	if pk == nil {
		writeErr(w, http.StatusNotFound, "passkeys are not enabled on this relay")
		return
	}
	sess, ok := s.pkTake("login:" + r.URL.Query().Get("session"))
	if !ok {
		writeErr(w, http.StatusBadRequest, "sign-in timed out — try again")
		return
	}
	var cred webauthn.CredentialJSON
	if err := decodeLoose(r, &cred); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	credID, handle, err := webauthn.ParseAssertionIDs(cred)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "passkey could not be verified")
		return
	}
	var key []byte
	var count uint32
	var userID string
	s.db.View(func(d *store.Data) {
		for _, u := range d.Users {
			for _, c := range u.Credentials {
				if bytes.Equal(c.ID, credID) {
					key, count, userID = c.PublicKey, c.SignCount, u.ID
				}
			}
		}
	})
	if key == nil || (handle != nil && string(handle) != userID) {
		writeErr(w, http.StatusUnauthorized, "unknown passkey for this relay")
		return
	}
	res, err := pk.FinishLogin(cred, sess.challenge, key, count)
	if err != nil {
		s.log.Warn("passkey sign-in rejected", "user", userID, "err", err)
		writeErr(w, http.StatusUnauthorized, "passkey could not be verified")
		return
	}
	var user *store.User
	s.db.Tx(func(d *store.Data) {
		if u := d.Users[userID]; u != nil {
			for i := range u.Credentials {
				if bytes.Equal(u.Credentials[i].ID, res.CredentialID) {
					u.Credentials[i].SignCount = res.SignCount
				}
			}
			c := *u
			user = &c
		}
	})
	if user == nil {
		writeErr(w, http.StatusUnauthorized, "account no longer exists")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": s.newSession(user.ID), "me": me(user)})
}

// decodeLoose accepts browser credential JSON, which carries extra fields we don't use.
func decodeLoose(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return errInvalidBody
	}
	return nil
}
