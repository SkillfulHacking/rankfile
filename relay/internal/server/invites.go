package server

import (
	"net/http"
	"net/url"
	"sort"
	"time"

	"github.com/SkillfulHacking/rankfile/relay/internal/store"
)

const linkInviteTTL = 24 * time.Hour

func validTC(tc *store.TimeControl) bool {
	return tc == nil || (tc.Initial >= 30 && tc.Initial <= 3*3600 && tc.Increment >= 0 && tc.Increment <= 180)
}

func validColor(c string) bool { return c == "w" || c == "b" || c == "r" }

func (s *Server) createInvite(w http.ResponseWriter, r *http.Request, cu ctxUser) {
	var req struct {
		To       string             `json:"to"`
		Email    string             `json:"email"`
		TC       *store.TimeControl `json:"tc"`
		Color    string             `json:"color"`
		ReturnTo string             `json:"returnTo"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !validTC(req.TC) || !validColor(req.Color) {
		writeErr(w, http.StatusBadRequest, "invalid game options")
		return
	}
	if !s.returnToAllowed(r, req.ReturnTo) {
		writeErr(w, http.StatusBadRequest, "this app isn't allowed to use this relay (add it with -app-origin)")
		return
	}
	if !s.limits.allow("invite:"+cu.user.ID, 30, 60) {
		writeErr(w, http.StatusTooManyRequests, "too many invites — try later")
		return
	}
	if req.To == cu.user.ID {
		writeErr(w, http.StatusBadRequest, "you can't invite yourself")
		return
	}
	tok := randToken(18)
	inv := &store.LinkInvite{From: cu.user.ID, To: req.To, TC: req.TC, Color: req.Color, ExpiresAt: time.Now().Add(linkInviteTTL).UnixMilli()}
	s.db.Tx(func(d *store.Data) {
		if req.To != "" && d.Users[req.To] == nil {
			inv.To = ""
		}
		d.Invites[hashToken(tok)] = inv
	})
	link := s.appLink(r, req.ReturnTo, "join/"+tok, nil)
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "url": link, "emailed": false, "expiresAt": inv.ExpiresAt})
}

func (s *Server) lookupInvite(tok string) (*store.LinkInvite, *store.User) {
	var inv *store.LinkInvite
	var from *store.User
	now := time.Now().UnixMilli()
	s.db.View(func(d *store.Data) {
		i := d.Invites[hashToken(tok)]
		if i == nil || i.ExpiresAt < now {
			return
		}
		c := *i
		inv = &c
		if u := d.Users[i.From]; u != nil {
			uc := *u
			from = &uc
		}
	})
	if from == nil {
		return nil, nil
	}
	return inv, from
}

func (s *Server) getInvite(w http.ResponseWriter, r *http.Request) {
	if !s.limits.allow("invite-get:"+s.clientIP(r), 60, 600) {
		writeErr(w, http.StatusTooManyRequests, "slow down")
		return
	}
	inv, from := s.lookupInvite(r.PathValue("token"))
	if inv == nil {
		writeErr(w, http.StatusNotFound, "invite not found or expired")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": map[string]string{"id": from.ID, "name": from.Name}, "tc": inv.TC, "color": inv.Color, "expiresAt": inv.ExpiresAt})
}

func (s *Server) revokeInvite(w http.ResponseWriter, r *http.Request, cu ctxUser) {
	h := hashToken(r.PathValue("token"))
	found := false
	s.db.Tx(func(d *store.Data) {
		if i := d.Invites[h]; i != nil && i.From == cu.user.ID {
			delete(d.Invites, h)
			found = true
		}
	})
	if !found {
		writeErr(w, http.StatusNotFound, "invite not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) acceptInvite(w http.ResponseWriter, r *http.Request, cu ctxUser) {
	h := hashToken(r.PathValue("token"))
	var inv *store.LinkInvite
	var from *store.User
	errMsg := ""
	s.db.Tx(func(d *store.Data) {
		i := d.Invites[h]
		if i == nil || i.ExpiresAt < time.Now().UnixMilli() {
			errMsg = "invite not found or expired"
			return
		}
		if i.From == cu.user.ID {
			errMsg = "that's your own invite — send it to someone else"
			return
		}
		if i.To != "" && i.To != cu.user.ID {
			if u := d.Users[i.To]; u != nil && u.Email != "" && u.Email != cu.user.Email {
				errMsg = "this invite was sent to someone else"
				return
			}
		}
		delete(d.Invites, h) // single use
		inv = i
		if u := d.Users[i.From]; u != nil {
			c := *u
			from = &c
		}
	})
	if errMsg != "" || from == nil {
		if errMsg == "" {
			errMsg = "the inviter's account no longer exists"
		}
		writeErr(w, http.StatusBadRequest, errMsg)
		return
	}
	g := s.hub.startGame(h[:16], from, cu.user, inv.TC, inv.Color)
	writeJSON(w, http.StatusOK, map[string]any{"game": s.hub.gameJSON(g)})
}

func (s *Server) emailInvite(w http.ResponseWriter, r *http.Request, cu ctxUser) {
	var req struct {
		Email    string `json:"email"`
		ReturnTo string `json:"returnTo"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.cfg.Mail.Enabled() && s.cfg.MagicLinkTo == nil {
		writeErr(w, http.StatusBadRequest, "this relay can't send email — share the link instead")
		return
	}
	if !s.returnToAllowed(r, req.ReturnTo) {
		writeErr(w, http.StatusBadRequest, "this app isn't allowed to use this relay")
		return
	}
	tok := r.PathValue("token")
	h := hashToken(tok)
	var to string
	errMsg := ""
	s.db.Tx(func(d *store.Data) {
		i := d.Invites[h]
		if i == nil || i.From != cu.user.ID || i.ExpiresAt < time.Now().UnixMilli() {
			errMsg = "invite not found or expired"
			return
		}
		if i.Emails >= 3 {
			errMsg = "this invite has been emailed enough times"
			return
		}
		if req.Email != "" {
			e, ok := normalizeEmail(req.Email)
			if !ok {
				errMsg = "enter a valid email address"
				return
			}
			to = e
		} else if u := d.Users[i.To]; u != nil && u.Email != "" {
			to = u.Email // never revealed to the inviter
		} else {
			errMsg = "enter an email address"
			return
		}
		i.Emails++
	})
	if errMsg != "" {
		writeErr(w, http.StatusBadRequest, errMsg)
		return
	}
	if !s.limits.allow("invite-mail:"+cu.user.ID, 10, 20) || !s.limits.allow("magic-email:"+to, 3, 6) {
		writeErr(w, http.StatusTooManyRequests, "too many emails — try later")
		return
	}
	// The emailed link signs them in (creating an account if needed) and continues into the invite.
	magic := randToken(32)
	s.db.Tx(func(d *store.Data) {
		d.Magic[hashToken(magic)] = &store.MagicToken{Email: to, Invite: tok, ExpiresAt: time.Now().Add(linkInviteTTL).UnixMilli()}
	})
	link := s.appLink(r, req.ReturnTo, "auth/magic/"+magic, url.Values{"invite": {tok}})
	s.deliverLink(to, cu.user.Name+" challenged you to chess", cu.user.Name+" invited you to a game of chess on Rankfile. Tap to sign in and play:", link)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) listGames(w http.ResponseWriter, r *http.Request, cu ctxUser) {
	var games []*store.Game
	s.db.View(func(d *store.Data) {
		for _, g := range d.Games {
			if g.White.ID == cu.user.ID || g.Black.ID == cu.user.ID {
				c := *g
				games = append(games, &c)
			}
		}
	})
	sort.Slice(games, func(i, j int) bool { return games[i].UpdatedAt > games[j].UpdatedAt })
	if len(games) > 30 {
		games = games[:30]
	}
	out := make([]map[string]any, 0, len(games))
	for _, g := range games {
		out = append(out, s.hub.gameJSON(g))
	}
	writeJSON(w, http.StatusOK, map[string]any{"games": out})
}

func (s *Server) getGame(w http.ResponseWriter, r *http.Request, cu ctxUser) {
	var g *store.Game
	s.db.View(func(d *store.Data) {
		if x := d.Games[r.PathValue("id")]; x != nil && (x.White.ID == cu.user.ID || x.Black.ID == cu.user.ID) {
			c := *x
			c.Moves = append([]string(nil), x.Moves...)
			g = &c
		}
	})
	if g == nil {
		writeErr(w, http.StatusNotFound, "game not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"game": s.hub.gameJSON(g)})
}
