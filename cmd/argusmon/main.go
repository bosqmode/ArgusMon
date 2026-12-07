package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"argusmon/internal"
)

func main() {
	addr := flag.String("addr", ":8081", "listen address")
	interval := flag.Duration("interval", time.Second, "sample interval")
	historySec := flag.Int("history", 300, "history window in seconds")
	procRoot := flag.String("proc", "/proc", "path to procfs mount")
	sysRoot := flag.String("sys", "/sys", "path to sysfs mount")
	hostnameFile := flag.String("hostname-file", "", "file to read the hostname from (e.g. host /etc/hostname in containers)")
	hostRoot := flag.String("host-root", "", "host filesystem root bind-mounted into the container (e.g. /host/root), for disk usage stats")
	flag.Parse()

	c := internal.NewCollector(*procRoot, *sysRoot, *hostnameFile, *hostRoot)
	hub := internal.NewHub(*historySec)
	srv := internal.NewServer(hub)

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// sampler loop
	go func() {
		t := time.NewTicker(*interval)
		defer t.Stop()
		// first sample immediately so the UI has data right away
		hub.Push(c.Collect())
		for range t.C {
			hub.Push(c.Collect())
		}
	}()

	go func() {
		log.Printf("argusmon listening on %s", *addr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server: %v", err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}
