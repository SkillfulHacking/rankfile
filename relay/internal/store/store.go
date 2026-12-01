// Package store keeps all relay state in memory and persists it to a single JSON
// file with atomic replace-on-write. Sized for a friends-and-family or mesh relay
// (hundreds of users), not for a public service.
package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Credential struct {
	ID        []byte `json:"id"`
	PublicKey []byte `json:"publicKey"` // COSE_Key bytes
	Alg       int    `json:"alg"`
	SignCount uint32 `json:"signCount"`
	CreatedAt int64  `json:"createdAt"`
}

type User struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Email       string       `json:"email,omitempty"`
	CreatedAt   int64        `json:"createdAt"`
	LastSeen    int64        `json:"lastSeen"`
	Credentials []Credential `json:"credentials,omitempty"`
}

type Session struct {
	UserID    string `json:"userId"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
}

type MagicToken struct {
	Email     string `json:"email"`
	Invite    string `json:"invite,omitempty"` // plaintext invite token to continue to, if any
	ExpiresAt int64  `json:"expiresAt"`
}

type TimeControl struct {
	Initial   int `json:"initial"`
	Increment int `json:"increment"`
}

type LinkInvite struct {
	From      string       `json:"from"`
	To        string       `json:"to,omitempty"`
	TC        *TimeControl `json:"tc"`
	Color     string       `json:"color"`
	ExpiresAt int64        `json:"expiresAt"`
	Emails    int          `json:"emails"`
}

type Player struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Result struct {
	Winner *string `json:"winner"`
	Reason string  `json:"reason"`
}

type Game struct {
	ID            string       `json:"id"`
	White         Player       `json:"white"`
	Black         Player       `json:"black"`
	TC            *TimeControl `json:"tc"`
	Moves         []string     `json:"moves"`
	ClockW        int64        `json:"clockW"`
	ClockB        int64        `json:"clockB"`
	TurnStartedAt int64        `json:"turnStartedAt"` // unix ms; 0 = not running
	Result        *Result      `json:"result"`
	DrawOffer     string       `json:"drawOffer,omitempty"`
	CreatedAt     int64        `json:"createdAt"`
	UpdatedAt     int64        `json:"updatedAt"`
}

// data is the persisted document. Secret tokens are stored only as SHA-256 hashes (map keys).
type data struct {
	Users    map[string]*User       `json:"users"`
	Sessions map[string]*Session    `json:"sessions"`
	Magic    map[string]*MagicToken `json:"magic"`
	Invites  map[string]*LinkInvite `json:"invites"`
	Games    map[string]*Game       `json:"games"`
}

type Store struct {
	mu    sync.Mutex
	path  string
	d     data
	dirty bool
	stop  chan struct{}
	done  chan struct{}
}

func Open(path string) (*Store, error) {
	s := &Store{path: path, stop: make(chan struct{}), done: make(chan struct{})}
	s.d = data{Users: map[string]*User{}, Sessions: map[string]*Session{}, Magic: map[string]*MagicToken{}, Invites: map[string]*LinkInvite{}, Games: map[string]*Game{}}
	if path != "" {
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := json.Unmarshal(b, &s.d); err != nil {
				return nil, err
			}
		case errors.Is(err, os.ErrNotExist):
		default:
			return nil, err
		}
		for _, m := range []any{&s.d.Users, &s.d.Sessions, &s.d.Magic, &s.d.Invites, &s.d.Games} {
			switch p := m.(type) {
			case *map[string]*User:
				if *p == nil {
					*p = map[string]*User{}
				}
			case *map[string]*Session:
				if *p == nil {
					*p = map[string]*Session{}
				}
			case *map[string]*MagicToken:
				if *p == nil {
					*p = map[string]*MagicToken{}
				}
			case *map[string]*LinkInvite:
				if *p == nil {
					*p = map[string]*LinkInvite{}
				}
			case *map[string]*Game:
				if *p == nil {
					*p = map[string]*Game{}
				}
			}
		}
	}
	go s.loop()
	return s, nil
}

// Tx runs fn with exclusive access and schedules a save. Keep fn short and non-blocking.
func (s *Store) Tx(fn func(d *Data)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn((*Data)(&s.d))
	s.dirty = true
}

// View runs fn with exclusive access without marking the store dirty.
func (s *Store) View(fn func(d *Data)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn((*Data)(&s.d))
}

// Data is the mutable view handed to Tx/View callbacks.
type Data data

func (s *Store) loop() {
	defer close(s.done)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	gc := time.NewTicker(10 * time.Minute)
	defer gc.Stop()
	for {
		select {
		case <-t.C:
			_ = s.Flush()
		case <-gc.C:
			s.gc()
		case <-s.stop:
			_ = s.Flush()
			return
		}
	}
}

func (s *Store) gc() {
	now := time.Now().UnixMilli()
	s.Tx(func(d *Data) {
		for k, v := range d.Sessions {
			if v.ExpiresAt < now {
				delete(d.Sessions, k)
			}
		}
		for k, v := range d.Magic {
			if v.ExpiresAt < now {
				delete(d.Magic, k)
			}
		}
		for k, v := range d.Invites {
			if v.ExpiresAt < now {
				delete(d.Invites, k)
			}
		}
		for k, g := range d.Games { // finished games are kept 90 days
			if g.Result != nil && now-g.UpdatedAt > 90*24*3600*1000 {
				delete(d.Games, k)
			}
		}
	})
}

// Flush writes the file if anything changed, via temp file + rename so a crash never leaves it half-written.
func (s *Store) Flush() error {
	s.mu.Lock()
	if !s.dirty || s.path == "" {
		s.mu.Unlock()
		return nil
	}
	b, err := json.Marshal(&s.d)
	s.dirty = false
	s.mu.Unlock()
	if err == nil {
		err = writeAtomic(s.path, b)
	}
	if err != nil {
		s.mu.Lock()
		s.dirty = true // retry on the next tick
		s.mu.Unlock()
	}
	return err
}

func writeAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) Close() error {
	close(s.stop)
	<-s.done
	return nil
}
