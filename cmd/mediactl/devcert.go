package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// cmdDevCert writes a self-signed certificate for local HTTPS (dev only). Idempotent: an
// existing certificate valid for at least 30 more days is kept.
func cmdDevCert(args []string) error {
	fs := flag.NewFlagSet("dev-cert", flag.ContinueOnError)
	dir := fs.String("dir", "/certs", "output directory (tls.crt, tls.key)")
	hosts := fs.String("hosts", "localhost,127.0.0.1", "comma-separated DNS names / IPs")
	if err := fs.Parse(args); err != nil {
		return err
	}
	crtPath, keyPath := filepath.Join(*dir, "tls.crt"), filepath.Join(*dir, "tls.key")
	if b, err := os.ReadFile(crtPath); err == nil { // #nosec G304 -- operator-chosen path
		if blk, _ := pem.Decode(b); blk != nil {
			if c, err := x509.ParseCertificate(blk.Bytes); err == nil && time.Until(c.NotAfter) > 30*24*time.Hour {
				if _, err := os.Stat(keyPath); err == nil {
					fmt.Printf("dev certificate present (valid until %s)\n", c.NotAfter.Format("2006-01-02"))
					return nil
				}
			}
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "media-service dev", Organization: []string{"media-service (development only)"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, h := range strings.Split(*hosts, ",") {
		if h = strings.TrimSpace(h); h == "" {
			continue
		}
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	if len(tmpl.DNSNames)+len(tmpl.IPAddresses) == 0 {
		return errors.New("no hosts")
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil { // #nosec G301 -- nginx (another uid) reads the certificate
		return err
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(crtPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil { // #nosec G306 -- public certificate
		return err
	}
	fmt.Printf("dev certificate written for %s\n", *hosts)
	return nil
}
