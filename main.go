// Veritas — local, multi-profile, truth-first job search and business agent.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"veritas/internal/app"
	"veritas/internal/web"
)

func main() {
	addr := flag.String("addr", env("VERITAS_ADDR", "127.0.0.1:8080"), "listen address (keep it on localhost)")
	data := flag.String("data", env("VERITAS_DATA", "./data"), "data directory")
	base := flag.String("base", env("VERITAS_BASE_URL", ""), "public base URL used for OAuth redirects (default http://localhost:<port>)")
	flag.Parse()

	port := (*addr)[strings.LastIndex(*addr, ":")+1:]
	var extraHosts []string
	if cs := os.Getenv("CODESPACE_NAME"); cs != "" {
		// GitHub Codespaces: forwarded ports are private to the owner by default.
		h := cs + "-" + port + "." + env("GITHUB_CODESPACES_PORT_FORWARDING_DOMAIN", "app.github.dev")
		extraHosts = append(extraHosts, h)
		if *base == "" || *base == "http://localhost:"+port {
			*base = "https://" + h
		}
	}
	if *base == "" {
		*base = "http://localhost:" + port
	}
	a, err := app.New(*data, strings.TrimRight(*base, "/"))
	if err != nil {
		log.Fatalf("abrir dados: %v", err)
	}
	srv := web.New(a)
	srv.Host = extraHosts
	if h := os.Getenv("VERITAS_ALLOWED_HOSTS"); h != "" {
		srv.Host = append(srv.Host, strings.Split(h, ",")...)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a.StartScheduler(ctx)

	hs := &http.Server{Addr: *addr, Handler: srv, ReadHeaderTimeout: 20 * time.Second}
	go func() {
		<-ctx.Done()
		sc, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sc)
	}()
	fmt.Printf("\n  Veritas a correr em %s\n  Dados em %s\n\n", *base, *data)
	if err := hs.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
