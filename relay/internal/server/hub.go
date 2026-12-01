package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SkillfulHacking/rankfile/relay/internal/store"
	"github.com/SkillfulHacking/rankfile/relay/internal/ws"
)

const (
	liveInviteTTL = 60 * time.Second
	readTimeout   = 75 * time.Second // client pings every 20 s
	sendBuffer    = 64
	flagGrace     = 750 // ms of latency forgiveness when a flag is claimed
)

var uciRe = regexp.MustCompile(`^[a-h][1-8][a-h][1-8][qrbn]?$`)

type client struct {
	user   string
	status string // online | away
	conn   *ws.Conn
	send   chan []byte
	done   chan struct{} // closed on disconnect; `send` is never closed, so senders can't race a close
}

type liveInvite struct {
	id      string
	from    string
	to      string
	tc      *store.TimeControl
	color   string
	expires time.Time
	timer   *time.Timer
}

// Hub tracks connections, presence and live invites, and relays game messages.
type Hub struct {
	s       *Server
	mu      sync.Mutex
	clients map[string]map[*client]struct{} // userID -> connections (tabs/devices)
	invites map[string]*liveInvite
	closed  bool
}

func newHub(s *Server) *Hub {
	return &Hub{s: s, clients: map[string]map[*client]struct{}{}, invites: map[string]*liveInvite{}}
}

func (h *Hub) close() {
	h.mu.Lock()
	h.closed = true
	var all []*client
	for _, set := range h.clients {
		for c := range set {
			all = append(all, c)
		}
	}
	h.mu.Unlock()
	for _, c := range all {
		c.conn.Close(ws.CloseGoingAway, "relay shutting down")
	}
}

func (h *Hub) serveWS(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); origin != "" && !h.s.originAllowed(r, origin) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	conn, err := ws.Upgrade(w, r, func(offered []string) string {
		if slices.Contains(offered, "rankfile.v1") {
			return "rankfile.v1"
		}
		return ""
	}, 16<<10)
	if err != nil {
		return
	}
	var token string
	for _, p := range conn.Protocols {
		if t, ok := strings.CutPrefix(p, "bearer."); ok {
			token = t
		}
	}
	u := h.s.userForToken(token)
	if u == nil {
		conn.Close(ws.CloseUnauthorized, "sign in required")
		return
	}
	c := &client{user: u.ID, status: "online", conn: conn, send: make(chan []byte, sendBuffer), done: make(chan struct{})}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		conn.Close(ws.CloseGoingAway, "relay shutting down")
		return
	}
	if h.clients[u.ID] == nil {
		h.clients[u.ID] = map[*client]struct{}{}
	}
	h.clients[u.ID][c] = struct{}{}
	h.mu.Unlock()

	go h.writer(c)
	h.sendTo(c, map[string]any{"t": "presence", "users": h.presenceList()})
	h.broadcastPresence(u.ID)
	h.readLoop(c)

	h.mu.Lock()
	delete(h.clients[u.ID], c)
	if len(h.clients[u.ID]) == 0 {
		delete(h.clients, u.ID)
	}
	h.mu.Unlock()
	close(c.done)
	h.s.db.Tx(func(d *store.Data) {
		if x := d.Users[u.ID]; x != nil {
			x.LastSeen = time.Now().UnixMilli()
		}
	})
	h.broadcastPresence(u.ID)
}

func (h *Hub) writer(c *client) {
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-c.done:
			return
		case b := <-c.send:
			if err := c.conn.WriteText(b); err != nil {
				c.conn.Close(ws.CloseGoingAway, "")
				return
			}
		case <-ping.C:
			if err := c.conn.Ping(); err != nil {
				return
			}
		}
	}
}

func (h *Hub) sendTo(c *client, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	select {
	case <-c.done: // already disconnected
	case c.send <- b:
	default: // a client this far behind is dropped rather than stalling everyone
		go c.conn.Close(ws.CloseGoingAway, "too slow")
	}
}

func (h *Hub) sendUser(userID string, v any) bool {
	h.mu.Lock()
	cs := make([]*client, 0, len(h.clients[userID]))
	for c := range h.clients[userID] {
		cs = append(cs, c)
	}
	h.mu.Unlock()
	for _, c := range cs {
		h.sendTo(c, v)
	}
	return len(cs) > 0
}

func (h *Hub) broadcast(v any) {
	h.mu.Lock()
	var cs []*client
	for _, set := range h.clients {
		for c := range set {
			cs = append(cs, c)
		}
	}
	h.mu.Unlock()
	for _, c := range cs {
		h.sendTo(c, v)
	}
}

// ---- presence ----

func (h *Hub) statusOf(userID string) string {
	set := h.clients[userID]
	if len(set) == 0 {
		return "offline"
	}
	for c := range set {
		if c.status == "online" {
			return "online"
		}
	}
	return "away"
}

func (h *Hub) publicUser(u *store.User) map[string]any {
	return map[string]any{"id": u.ID, "name": u.Name, "status": h.statusOf(u.ID), "lastSeen": u.LastSeen, "hasEmail": u.Email != ""}
}

func (h *Hub) presenceList() []map[string]any {
	var users []*store.User
	h.s.db.View(func(d *store.Data) {
		for _, u := range d.Users {
			c := *u
			users = append(users, &c)
		}
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]map[string]any, 0, len(users))
	for _, u := range users {
		out = append(out, h.publicUser(u))
	}
	return out
}

func (h *Hub) broadcastPresence(userID string) {
	var u *store.User
	h.s.db.View(func(d *store.Data) {
		if x := d.Users[userID]; x != nil {
			c := *x
			u = &c
		}
	})
	if u == nil {
		return
	}
	h.mu.Lock()
	msg := map[string]any{"t": "presence_update", "user": h.publicUser(u)}
	h.mu.Unlock()
	h.broadcast(msg)
}

func (h *Hub) userRenamed(userID string) { h.broadcastPresence(userID) }

// ---- messages ----

type inbound struct {
	T      string             `json:"t"`
	Status string             `json:"status"`
	To     string             `json:"to"`
	TC     *store.TimeControl `json:"tc"`
	Color  string             `json:"color"`
	ID     string             `json:"id"`
	Game   string             `json:"game"`
	UCI    string             `json:"uci"`
	Ply    int                `json:"ply"`
	Accept bool               `json:"accept"`
	Winner *string            `json:"winner"`
	Reason string             `json:"reason"`
}

func (h *Hub) readLoop(c *client) {
	for {
		_ = c.conn.SetReadDeadline(time.Now().Add(readTimeout))
		b, err := c.conn.ReadText()
		if err != nil {
			var ce *ws.CloseError
			if !errors.As(err, &ce) {
				c.conn.Close(ws.CloseGoingAway, "")
			}
			return
		}
		if !h.s.limits.allow("ws:"+c.user, 120, 3600*20) {
			h.sendTo(c, map[string]any{"t": "error", "msg": "slow down"})
			continue
		}
		var m inbound
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		h.handle(c, m)
	}
}

func (h *Hub) errTo(c *client, msg string) { h.sendTo(c, map[string]any{"t": "error", "msg": msg}) }

func (h *Hub) handle(c *client, m inbound) {
	switch m.T {
	case "ping":
	case "status":
		if m.Status == "online" || m.Status == "away" {
			h.mu.Lock()
			changed := c.status != m.Status
			c.status = m.Status
			h.mu.Unlock()
			if changed {
				h.broadcastPresence(c.user)
			}
		}
	case "challenge":
		h.challenge(c, m)
	case "invite_accept":
		h.acceptLive(c, m.ID)
	case "invite_decline":
		h.mu.Lock()
		inv := h.invites[m.ID]
		if inv != nil && inv.to == c.user {
			inv.timer.Stop()
			delete(h.invites, m.ID)
		}
		h.mu.Unlock()
		if inv != nil && inv.to == c.user {
			h.sendUser(inv.from, map[string]any{"t": "invite_declined", "id": inv.id, "by": c.user})
			h.sendUser(inv.to, map[string]any{"t": "invite_cancelled", "id": inv.id})
		}
	case "invite_cancel":
		h.mu.Lock()
		inv := h.invites[m.ID]
		if inv != nil && inv.from == c.user {
			inv.timer.Stop()
			delete(h.invites, m.ID)
		}
		h.mu.Unlock()
		if inv != nil && inv.from == c.user {
			h.sendUser(inv.to, map[string]any{"t": "invite_cancelled", "id": inv.id})
		}
	case "move", "resign", "draw_offer", "draw_reply", "flag", "end", "sync":
		h.gameMsg(c, m)
	}
}

func (h *Hub) challenge(c *client, m inbound) {
	if !validTC(m.TC) || !validColor(m.Color) || m.To == "" || m.To == c.user {
		h.errTo(c, "invalid challenge")
		return
	}
	var from *store.User
	h.s.db.View(func(d *store.Data) {
		if u := d.Users[c.user]; u != nil {
			x := *u
			from = &x
		}
	})
	if from == nil {
		return
	}
	id := newID()
	h.mu.Lock()
	online := len(h.clients[m.To]) > 0
	if !online {
		h.mu.Unlock()
		h.sendTo(c, map[string]any{"t": "invite_failed", "id": id, "to": m.To, "reason": "offline"})
		return
	}
	pending := 0
	for _, inv := range h.invites {
		if inv.from == c.user {
			pending++
		}
	}
	if pending >= 5 {
		h.mu.Unlock()
		h.errTo(c, "too many open challenges")
		return
	}
	inv := &liveInvite{id: id, from: c.user, to: m.To, tc: m.TC, color: m.Color, expires: time.Now().Add(liveInviteTTL)}
	inv.timer = time.AfterFunc(liveInviteTTL, func() {
		h.mu.Lock()
		_, still := h.invites[id]
		delete(h.invites, id)
		h.mu.Unlock()
		if still {
			h.sendUser(inv.from, map[string]any{"t": "invite_failed", "id": id, "to": inv.to, "reason": "expired"})
			h.sendUser(inv.to, map[string]any{"t": "invite_cancelled", "id": id})
		}
	})
	h.invites[id] = inv
	h.mu.Unlock()
	h.sendUser(m.To, map[string]any{"t": "invite", "invite": map[string]any{
		"id": id, "from": map[string]string{"id": from.ID, "name": from.Name}, "tc": m.TC, "color": m.Color, "expiresAt": inv.expires.UnixMilli(),
	}})
	h.sendTo(c, map[string]any{"t": "invite_sent", "id": id, "to": m.To})
}

func (h *Hub) acceptLive(c *client, id string) {
	h.mu.Lock()
	inv := h.invites[id]
	if inv == nil || inv.to != c.user {
		h.mu.Unlock()
		h.errTo(c, "that challenge has expired")
		return
	}
	inv.timer.Stop()
	delete(h.invites, id)
	h.mu.Unlock()
	var from, to *store.User
	h.s.db.View(func(d *store.Data) {
		if u := d.Users[inv.from]; u != nil {
			x := *u
			from = &x
		}
		if u := d.Users[inv.to]; u != nil {
			x := *u
			to = &x
		}
	})
	if from == nil || to == nil {
		return
	}
	h.startGame(id, from, to, inv.tc, inv.color)
}

// startGame creates a game between inviter and invitee and tells both.
func (h *Hub) startGame(id string, inviter, invitee *store.User, tc *store.TimeControl, inviterColor string) *store.Game {
	if inviterColor == "r" {
		if randToken(1)[0]%2 == 0 {
			inviterColor = "w"
		} else {
			inviterColor = "b"
		}
	}
	white, black := inviter, invitee
	if inviterColor == "b" {
		white, black = invitee, inviter
	}
	now := time.Now().UnixMilli()
	var ms int64
	if tc != nil {
		ms = int64(tc.Initial) * 1000
	}
	g := &store.Game{
		ID: id, White: store.Player{ID: white.ID, Name: white.Name}, Black: store.Player{ID: black.ID, Name: black.Name},
		TC: tc, Moves: []string{}, ClockW: ms, ClockB: ms, CreatedAt: now, UpdatedAt: now,
	}
	h.s.db.Tx(func(d *store.Data) { d.Games[id] = g })
	c := *g
	msg := map[string]any{"t": "game_start", "game": h.gameJSON(&c)}
	h.sendUser(white.ID, msg)
	h.sendUser(black.ID, msg)
	return &c
}

func (h *Hub) gameJSON(g *store.Game) map[string]any {
	var started any
	if g.TurnStartedAt != 0 && g.Result == nil {
		started = g.TurnStartedAt
	}
	var result any
	if g.Result != nil {
		result = map[string]any{"winner": g.Result.Winner, "reason": g.Result.Reason}
	}
	moves := g.Moves
	if moves == nil {
		moves = []string{}
	}
	return map[string]any{
		"id": g.ID, "white": g.White, "black": g.Black, "tc": g.TC, "moves": moves,
		"clock": map[string]int64{"w": g.ClockW, "b": g.ClockB}, "result": result,
		"turnStartedAt": started, "serverNow": time.Now().UnixMilli(),
	}
}

func strp(s string) *string { return &s }

// gameMsg handles in-game messages. All game mutation happens inside one store transaction.
func (h *Hub) gameMsg(c *client, m inbound) {
	var out []func()
	var errMsg string
	h.s.db.Tx(func(d *store.Data) {
		g := d.Games[m.Game]
		if g == nil {
			errMsg = "game not found"
			return
		}
		var me string
		switch c.user {
		case g.White.ID:
			me = "w"
		case g.Black.ID:
			me = "b"
		default:
			errMsg = "not your game"
			return
		}
		opp := map[string]string{"w": "b", "b": "w"}[me]
		players := []string{g.White.ID, g.Black.ID}
		now := time.Now().UnixMilli()
		toMove := "w"
		if len(g.Moves)%2 == 1 {
			toMove = "b"
		}
		end := func(winner *string, reason string) {
			if g.Result != nil {
				return
			}
			if g.TC != nil && g.TurnStartedAt != 0 {
				if toMove == "w" {
					g.ClockW = max(0, g.ClockW-(now-g.TurnStartedAt))
				} else {
					g.ClockB = max(0, g.ClockB-(now-g.TurnStartedAt))
				}
			}
			g.Result = &store.Result{Winner: winner, Reason: reason}
			g.TurnStartedAt = 0
			g.DrawOffer = ""
			g.UpdatedAt = now
			msg := map[string]any{"t": "game_end", "game": g.ID, "result": map[string]any{"winner": winner, "reason": reason}, "clock": map[string]int64{"w": g.ClockW, "b": g.ClockB}}
			out = append(out, func() {
				for _, p := range players {
					h.sendUser(p, msg)
				}
			})
		}
		if m.T == "sync" {
			snap := h.gameJSON(g)
			out = append(out, func() { h.sendTo(c, map[string]any{"t": "game_state", "game": snap}) })
			return
		}
		if g.Result != nil {
			errMsg = "game is over"
			return
		}
		switch m.T {
		case "move":
			if toMove != me {
				errMsg = "not your turn"
				return
			}
			if !uciRe.MatchString(m.UCI) || m.Ply != len(g.Moves)+1 {
				snap := h.gameJSON(g)
				out = append(out, func() { h.sendTo(c, map[string]any{"t": "game_state", "game": snap}) })
				return
			}
			if g.TC != nil && g.TurnStartedAt != 0 {
				left := g.ClockW
				if me == "b" {
					left = g.ClockB
				}
				left -= now - g.TurnStartedAt
				if left <= -flagGrace {
					end(strp(opp), "timeout")
					return
				}
				left = max(left, 0) + int64(g.TC.Increment)*1000
				if me == "w" {
					g.ClockW = left
				} else {
					g.ClockB = left
				}
			}
			g.Moves = append(g.Moves, m.UCI)
			g.DrawOffer = ""
			if g.TC != nil {
				g.TurnStartedAt = now // first move is free; every later turn is timed
			}
			g.UpdatedAt = now
			msg := map[string]any{"t": "move", "game": g.ID, "uci": m.UCI, "ply": len(g.Moves), "clock": map[string]int64{"w": g.ClockW, "b": g.ClockB}, "serverNow": now}
			out = append(out, func() {
				for _, p := range players {
					h.sendUser(p, msg)
				}
			})
		case "resign":
			end(strp(opp), "resignation")
		case "flag":
			if g.TC == nil || g.TurnStartedAt == 0 {
				return
			}
			left := g.ClockW
			if toMove == "b" {
				left = g.ClockB
			}
			if left-(now-g.TurnStartedAt) <= 0 {
				end(strp(map[string]string{"w": "b", "b": "w"}[toMove]), "timeout")
			}
		case "end":
			// The mover's client reports checkmate / stalemate / draws it detected after a move.
			// Only accepted from the player who just moved, and only for rule-based endings.
			lastMover := "b"
			if len(g.Moves)%2 == 1 {
				lastMover = "w"
			}
			if me != lastMover {
				errMsg = "only the player who just moved can report the result"
				return
			}
			switch m.Reason {
			case "checkmate":
				end(strp(me), "checkmate")
			case "stalemate", "insufficient", "repetition", "fifty-move":
				end(nil, m.Reason)
			default:
				errMsg = "unknown result"
			}
		case "draw_offer":
			if g.DrawOffer == "" {
				g.DrawOffer = me
				msg := map[string]any{"t": "draw_offer", "game": g.ID, "from": me}
				out = append(out, func() {
					for _, p := range players {
						h.sendUser(p, msg)
					}
				})
			}
		case "draw_reply":
			if g.DrawOffer != opp {
				return
			}
			if m.Accept {
				end(nil, "agreement")
			} else {
				g.DrawOffer = ""
				msg := map[string]any{"t": "draw_declined", "game": g.ID}
				out = append(out, func() { h.sendUser(map[string]string{"w": g.White.ID, "b": g.Black.ID}[opp], msg) })
			}
		}
	})
	if errMsg != "" {
		h.errTo(c, errMsg)
	}
	for _, f := range out {
		f()
	}
}
