// Command rankfile-relay runs the Rankfile relay: accounts, presence, invites and
// online games for the Rankfile web app. One static binary, one JSON data file.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SkillfulHacking/rankfile/relay/internal/server"
	"github.com/SkillfulHacking/rankfile/relay/internal/store"
	"github.com/SkillfulHacking/rankfile/relay/internal/webauthn"
)

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func main() {
	var (
		addr       = flag.String("addr", env("RANKFILE_ADDR", ":8080"), "listen address")
		dataPath   = flag.String("data", env("RANKFILE_DATA", "rankfile-data.json"), "data file")
		name       = flag.String("name", env("RANKFILE_NAME", "Rankfile relay"), "relay name shown in the app")
		publicURL  = flag.String("public-url", env("RANKFILE_PUBLIC_URL", ""), "URL browsers use to reach this relay (default: from the request)")
		appOrigins = flag.String("app-origin", env("RANKFILE_APP_ORIGINS", "https://skillfulhacking.github.io"), "comma-separated origins of the web app allowed to use this relay, or * for any")
		openSignup = flag.Bool("open-signup", env("RANKFILE_OPEN_SIGNUP", "") == "1", "allow name-only accounts (trusted LAN/mesh only)")
		webDir     = flag.String("web", env("RANKFILE_WEB_DIR", ""), "serve the built web app from this directory (mesh mode)")
		trustProxy = flag.Bool("trust-proxy", env("RANKFILE_TRUST_PROXY", "") == "1", "trust X-Forwarded-For/-Proto from a reverse proxy")
		tlsCert    = flag.String("tls-cert", env("RANKFILE_TLS_CERT", ""), "TLS certificate file (optional)")
		tlsKey     = flag.String("tls-key", env("RANKFILE_TLS_KEY", ""), "TLS key file (optional)")
		rpID       = flag.String("rp-id", env("RANKFILE_RP_ID", ""), "passkey relying-party ID: the web app's hostname, e.g. skillfulhacking.github.io (empty = passkeys off)")
		smtpHost   = flag.String("smtp-host", env("RANKFILE_SMTP_HOST", ""), "SMTP server for magic links (empty = links go to the log)")
		smtpPort   = flag.Int("smtp-port", atoi(env("RANKFILE_SMTP_PORT", "0")), "SMTP port (default 587, or 465 with -smtp-tls=tls)")
		smtpUser   = flag.String("smtp-user", env("RANKFILE_SMTP_USER", ""), "SMTP username")
		smtpFrom   = flag.String("smtp-from", env("RANKFILE_SMTP_FROM", ""), "From address, e.g. 'Rankfile <chess@example.net>'")
		smtpTLS    = flag.String("smtp-tls", env("RANKFILE_SMTP_TLS", "starttls"), "starttls | tls | none")
		version    = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()
	if *version {
		fmt.Println("rankfile-relay", server.Version)
		return
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	origins := splitList(*appOrigins)
	var pk *webauthn.Config
	if *rpID != "" {
		var pkOrigins []string
		for _, o := range origins {
			if u, err := url.Parse(o); err == nil && (u.Hostname() == *rpID || strings.HasSuffix(u.Hostname(), "."+*rpID)) {
				pkOrigins = append(pkOrigins, o)
			}
		}
		if *publicURL != "" && *webDir != "" {
			pkOrigins = append(pkOrigins, strings.TrimRight(*publicURL, "/"))
		}
		if len(pkOrigins) == 0 {
			log.Error("-rp-id must match the host of an -app-origin (or of -public-url when serving -web)", "rp-id", *rpID)
			os.Exit(2)
		}
		pk = &webauthn.Config{RPID: *rpID, RPName: *name, Origins: pkOrigins}
	}

	db, err := store.Open(*dataPath)
	if err != nil {
		log.Error("open data file", "err", err)
		os.Exit(1)
	}
	srv := server.New(server.Config{
		Name: *name, PublicURL: *publicURL, AppOrigins: origins, OpenSignup: *openSignup, WebDir: *webDir, TrustProxy: *trustProxy,
		Passkeys: pk, Logger: log,
		Mail: server.MailConfig{Host: *smtpHost, Port: *smtpPort, User: *smtpUser, Password: os.Getenv("RANKFILE_SMTP_PASSWORD"), From: *smtpFrom, TLSMode: *smtpTLS},
	}, db)

	hs := &http.Server{Addr: *addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		log.Info("relay listening", "addr", *addr, "origins", origins, "passkeys", pk != nil, "email", *smtpHost != "", "openSignup", *openSignup, "web", *webDir)
		var err error
		if *tlsCert != "" {
			err = hs.ListenAndServeTLS(*tlsCert, *tlsKey)
		} else {
			err = hs.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Info("shutting down")
	srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = hs.Shutdown(ctx)
	_ = db.Close()
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimRight(strings.TrimSpace(p), "/"); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
