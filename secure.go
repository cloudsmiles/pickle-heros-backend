package main

import (
	"crypto/tls"
	"errors"
	"net"
)

// Plaintext is confined to local development. Validate the actual bound IP
// (including wildcard binds), not a DNS name supplied on the command line.
func openRelay(address, certFile, keyFile string, lan bool) (net.Listener, error) {
	if (certFile == "") != (keyFile == "") {
		return nil, errors.New("supply both -tls-cert and -tls-key")
	}
	var cfg *tls.Config
	if certFile != "" {
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, err
		}
		cfg = &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		}
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	if cfg != nil {
		return tls.NewListener(ln, cfg), nil
	}
	ip := ln.Addr().(*net.TCPAddr).IP
	if !ip.IsLoopback() && !(lan && ip.IsPrivate()) {
		ln.Close()
		return nil, errors.New("public listeners require TLS; for a trusted private interface specify -lan")
	}
	return ln, nil
}
