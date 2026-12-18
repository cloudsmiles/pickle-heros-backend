package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:7777", "TCP listen address")
	cert := flag.String("tls-cert", "", "PEM certificate chain")
	key := flag.String("tls-key", "", "PEM private key")
	lan := flag.Bool("lan", false, "allow plaintext on an explicitly bound private interface")
	clients := flag.Int("clients", 512, "connection limit including handshakes")
	perIP := flag.Int("per-ip", 0, "connection limit per source IP, 0 disables the limit")
	flag.Parse()
	if *clients < 2 || *clients > 65536 || *perIP < 0 || *perIP > *clients {
		log.Fatal("invalid connection limits")
	}
	cfg := defaults()
	cfg.maxClients, cfg.perIP = *clients, *perIP
	listener, err := openRelay(*addr, *cert, *key, *lan)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("Pickle Heroes relay v%d TLS=%t listening on %s", version, *cert != "", listener.Addr())
	if err := serve(ctx, listener, cfg); err != nil {
		log.Fatal(err)
	}
}
