package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPublicBindRequiresTLS(t *testing.T) {
	for _, c := range [][3]string{
		{"0.0.0.0:0", "", ""},
		{"127.0.0.1:0", "missing", ""},
		{"127.0.0.1:0", "", "missing"},
		{"127.0.0.1:0", "missing", "missing"},
	} {
		if ln, err := openRelay(c[0], c[1], c[2], true); err == nil {
			ln.Close()
			t.Fatal("opened insecure listener", c[0])
		}
	}
	ln, err := openRelay("127.0.0.1:0", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
}

func certificate(t *testing.T) (string, string, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	cert, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "test.crt"), filepath.Join(dir, "test.key")
	chain := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})
	if err := os.WriteFile(certPath, chain, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: priv}), 0600); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(chain) {
		t.Fatal("invalid test chain")
	}
	return certPath, keyPath, roots
}

func TestSecureRoom(t *testing.T) {
	public, private, roots := certificate(t)
	ln, err := openRelay("127.0.0.1:0", public, private, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, defaults()) }()
	defer func() {
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(4 * time.Second):
			t.Error("secure relay did not exit")
		}
	}()
	addr := ln.Addr().String()
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	// Clients must trust the right key. No fallback to a plaintext session.
	if conn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{RootCAs: x509.NewCertPool()}); err == nil {
		conn.Close()
		t.Fatal("unexpected certificate accepted")
	}
	plain := dial(t, addr)
	plain.write(t, `{"op":"create","v":1,"size":2,"hero":"Xia"}`)
	if _, err := plain.reader.ReadByte(); err == nil {
		t.Fatal("plaintext accepted")
	}
	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		conn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{RootCAs: roots, MinVersion: version, MaxVersion: version})
		if err != nil {
			t.Fatal(err)
		}
		if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		c := client{conn, bufio.NewReader(conn)}
		c.write(t, `{"op":"create","v":1,"size":2,"court":0,"hero":"Kai"}`)
		c.read(t, "welcome")
		c.status(t, false)
		c.write(t, `{"op":"ping"}`)
		c.read(t, "pong")
		c.write(t, `{"op":"leave"}`)
		c.read(t, "closed")
		conn.Close()
	}
}

func TestSourceLimit(t *testing.T) {
	cfg := defaults()
	cfg.perIP = 1
	h := newHub(cfg)
	p := h.register("source-a")
	if p == nil || h.register("source-a") != nil || h.register("source-b") == nil {
		t.Fatal("unexpected source admission")
	}
	a, b := net.Pipe()
	b.Close()
	h.handle(p, a)
	if len(h.bySource) != 1 || h.register("source-a") == nil {
		t.Fatal("connection quota not released")
	}
	h.shutdown()
}
