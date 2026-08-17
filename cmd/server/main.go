package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/haijie/shipping-dispatch/internal/domain"
	"github.com/haijie/shipping-dispatch/internal/scheduler"
	"github.com/haijie/shipping-dispatch/internal/service"
	"github.com/haijie/shipping-dispatch/internal/store"
	"github.com/haijie/shipping-dispatch/internal/transport"
)

const (
	defaultPort     = "49332"
	defaultDataFile = "/var/lib/shipping-dispatch/state.json"
	defaultInterval = 30 * time.Second
)

func main() {
	addr := flag.String("addr", ":"+envOr("PORT", defaultPort), "listen address")
	dataFile := flag.String("data", envOr("DATA_FILE", defaultDataFile), "path to the persistence file (empty disables disk)")
	interval := flag.Duration("scan-interval", defaultInterval, "background timeout-scan interval")
	flag.Parse()

	clock := domain.RealClock{}
	st, err := store.New(*dataFile, clock)
	if err != nil {
		log.Fatalf("store init: %v", err)
	}
	svc := service.New(st, clock)
	sched := scheduler.New(svc, clock, *interval)
	sched.Start()
	defer sched.Stop()

	srv := transport.New(svc)
	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("shipping-dispatch listening on %s (data=%s)", *addr, *dataFile)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Println("shutting down")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
